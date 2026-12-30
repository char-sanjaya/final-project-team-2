package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	_ "github.com/lib/pq"
)

func main() {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}

	db, err := sql.Open("postgres", cfg.databaseURL)
	if err != nil {
		log.Fatal("open database: ", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		log.Fatal("connect to database: ", err)
	}
	if err := initializeSchema(ctx, db); err != nil {
		log.Fatal("initialize database schema: ", err)
	}

	app := &application{
		db:              db,
		auth:            cfg.auth,
		xenditAPIKey:    cfg.xenditAPIKey,
		xenditAPIURL:    cfg.xenditAPIURL,
		callbackToken:   cfg.callbackToken,
		notificationURL: cfg.notificationURL,
		httpClient:      &http.Client{Timeout: 15 * time.Second},
	}
	mux := http.NewServeMux()
	app.routes(mux)

	server := &http.Server{
		Addr:              ":" + cfg.port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	workerCtx, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	go app.expirationWorker(workerCtx)
	go func() {
		log.Printf("donation service listening on :%s", cfg.port)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal("HTTP server: ", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP server shutdown: %v", err)
	}
}

func initializeSchema(ctx context.Context, db *sql.DB) error {
	const schema = `
CREATE TABLE IF NOT EXISTS goods_donations (
    id TEXT PRIMARY KEY,
    donor_id TEXT NOT NULL,
    organization_id TEXT NOT NULL,
    need_id TEXT NOT NULL,
    drop_off_location_id TEXT NOT NULL,
    quantity INTEGER NOT NULL CHECK (quantity > 0),
    scheduled_delivery_at TIMESTAMPTZ NOT NULL,
    notes TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'verified', 'rejected', 'cancelled')),
    verification_notes TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS goods_donations_donor_created_idx
    ON goods_donations (donor_id, created_at DESC);
CREATE INDEX IF NOT EXISTS goods_donations_org_created_idx
    ON goods_donations (organization_id, created_at DESC);
CREATE INDEX IF NOT EXISTS goods_donations_need_status_idx
    ON goods_donations (need_id, status);

CREATE TABLE IF NOT EXISTS money_donations (
    id TEXT PRIMARY KEY,
    donor_id TEXT NOT NULL,
    organization_id TEXT NOT NULL,
    amount BIGINT NOT NULL CHECK (amount > 0),
    message TEXT NOT NULL DEFAULT '',
    external_id TEXT NOT NULL UNIQUE,
    invoice_url TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'paid', 'expired')),
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS money_donations_donor_created_idx
    ON money_donations (donor_id, created_at DESC);
CREATE INDEX IF NOT EXISTS money_donations_org_created_idx
    ON money_donations (organization_id, created_at DESC);
CREATE INDEX IF NOT EXISTS money_donations_expiration_idx
    ON money_donations (expires_at) WHERE status = 'pending';
`
	_, err := db.ExecContext(ctx, schema)
	return err
}

func (a *application) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", a.health)
	mux.HandleFunc("GET /openapi.yaml", a.openAPISpec)
	mux.HandleFunc("GET /swagger/", a.swaggerUI)

	mux.Handle("POST /goods-donations", a.requireRole(roleDonor, a.createGoodsDonation))
	mux.Handle("GET /goods-donations", a.requireRoleEither(roleDonor, roleOrganization, a.listGoodsDonations))
	mux.Handle("GET /goods-donations/{id}", a.requireRoleEither(roleDonor, roleOrganization, a.getGoodsDonation))
	mux.Handle("PATCH /goods-donations/{id}/cancel", a.requireRole(roleDonor, a.cancelGoodsDonation))
	mux.Handle("PATCH /goods-donations/{id}/verify", a.requireRole(roleOrganization, a.verifyGoodsDonation))

	mux.Handle("POST /money-donations", a.requireRole(roleDonor, a.createMoneyDonation))
	mux.Handle("GET /money-donations", a.requireRoleEither(roleDonor, roleOrganization, a.listMoneyDonations))
	mux.Handle("GET /money-donations/{id}", a.requireRoleEither(roleDonor, roleOrganization, a.getMoneyDonation))
	mux.Handle("GET /donations/summary", a.requireRole(roleOrganization, a.donationsSummary))
	mux.HandleFunc("POST /payments/webhook", a.paymentWebhook)
}

func (a *application) health(w http.ResponseWriter, r *http.Request) {
	if err := a.db.PingContext(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *application) openAPISpec(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, "openapi.yaml")
}

func (a *application) swaggerUI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprint(w, `<!doctype html>
<html><head><title>Donation Service API</title><link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css"></head>
<body><div id="swagger-ui"></div><script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
<script>SwaggerUIBundle({url:"/openapi.yaml",dom_id:"#swagger-ui"});</script></body></html>`)
}

func parseStatusFilter(r *http.Request, allowed ...string) (string, error) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status == "" {
		return "", nil
	}
	for _, candidate := range allowed {
		if status == candidate {
			return status, nil
		}
	}
	return "", fmt.Errorf("unsupported status %q", status)
}

func (a *application) expirationWorker(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		if err := a.expireMoneyDonations(ctx); err != nil {
			log.Printf("expire money donations: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
