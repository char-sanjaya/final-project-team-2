package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type application struct {
	db              *sql.DB
	auth            map[string]identity
	xenditAPIKey    string
	xenditAPIURL    string
	callbackToken   string
	notificationURL string
	httpClient      *http.Client
}

type goodsDonation struct {
	ID                  string    `json:"id"`
	DonorID             string    `json:"donor_id"`
	OrganizationID      string    `json:"organization_id"`
	NeedID              string    `json:"need_id"`
	DropOffLocationID   string    `json:"drop_off_location_id"`
	Quantity            int       `json:"quantity"`
	ScheduledDeliveryAt time.Time `json:"scheduled_delivery_at"`
	Notes               string    `json:"notes"`
	Status              string    `json:"status"`
	VerificationNotes   string    `json:"verification_notes,omitempty"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

type moneyDonation struct {
	ID             string    `json:"id"`
	DonorID        string    `json:"donor_id"`
	OrganizationID string    `json:"organization_id"`
	Amount         int64     `json:"amount"`
	Message        string    `json:"message"`
	ExternalID     string    `json:"external_id"`
	InvoiceURL     string    `json:"invoice_url"`
	Status         string    `json:"status"`
	ExpiresAt      time.Time `json:"expires_at"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type createGoodsRequest struct {
	OrganizationID      string    `json:"organization_id"`
	NeedID              string    `json:"need_id"`
	DropOffLocationID   string    `json:"drop_off_location_id"`
	Quantity            int       `json:"quantity"`
	ScheduledDeliveryAt time.Time `json:"scheduled_delivery_at"`
	Notes               string    `json:"notes"`
}

type createMoneyRequest struct {
	OrganizationID string `json:"organization_id"`
	Amount         int64  `json:"amount"`
	Message        string `json:"message"`
}

func (a *application) createGoodsDonation(w http.ResponseWriter, r *http.Request, actor identity) {
	var input createGoodsRequest
	if !decodeJSON(w, r, &input) {
		return
	}
	if strings.TrimSpace(input.OrganizationID) == "" || strings.TrimSpace(input.NeedID) == "" ||
		strings.TrimSpace(input.DropOffLocationID) == "" || input.Quantity < 1 || input.ScheduledDeliveryAt.IsZero() {
		writeError(w, http.StatusBadRequest, "organization_id, need_id, drop_off_location_id, positive quantity, and scheduled_delivery_at are required")
		return
	}
	id, err := newID()
	if err != nil {
		log.Printf("create goods donation ID: %v", err)
		writeError(w, http.StatusInternalServerError, "could not create donation")
		return
	}
	const query = `INSERT INTO goods_donations
(id, donor_id, organization_id, need_id, drop_off_location_id, quantity, scheduled_delivery_at, notes)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
RETURNING id, donor_id, organization_id, need_id, drop_off_location_id, quantity,
scheduled_delivery_at, notes, status, verification_notes, created_at, updated_at`
	donation, err := scanGoods(a.db.QueryRowContext(r.Context(), query, id, actor.id, strings.TrimSpace(input.OrganizationID),
		strings.TrimSpace(input.NeedID), strings.TrimSpace(input.DropOffLocationID), input.Quantity,
		input.ScheduledDeliveryAt, input.Notes))
	if err != nil {
		log.Printf("insert goods donation: %v", err)
		writeError(w, http.StatusInternalServerError, "could not save donation")
		return
	}
	writeJSON(w, http.StatusCreated, donation)
}

func (a *application) listGoodsDonations(w http.ResponseWriter, r *http.Request, actor identity) {
	status, err := parseStatusFilter(r, "pending", "verified", "rejected", "cancelled")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var rows *sql.Rows
	if actor.role == roleDonor {
		rows, err = a.db.QueryContext(r.Context(), `SELECT `+goodsColumns+` FROM goods_donations
WHERE donor_id=$1 AND ($2='' OR status=$2) ORDER BY created_at DESC`, actor.id, status)
	} else {
		rows, err = a.db.QueryContext(r.Context(), `SELECT `+goodsColumns+` FROM goods_donations
WHERE organization_id=$1 AND ($2='' OR status=$2) ORDER BY created_at DESC`, actor.id, status)
	}
	if err != nil {
		log.Printf("list goods donations: %v", err)
		writeError(w, http.StatusInternalServerError, "could not list donations")
		return
	}
	defer rows.Close()
	donations := make([]goodsDonation, 0)
	for rows.Next() {
		donation, scanErr := scanGoods(rows)
		if scanErr != nil {
			log.Printf("scan goods donation: %v", scanErr)
			writeError(w, http.StatusInternalServerError, "could not read donations")
			return
		}
		donations = append(donations, donation)
	}
	if err := rows.Err(); err != nil {
		log.Printf("iterate goods donations: %v", err)
		writeError(w, http.StatusInternalServerError, "could not read donations")
		return
	}
	writeJSON(w, http.StatusOK, donations)
}

func (a *application) getGoodsDonation(w http.ResponseWriter, r *http.Request, actor identity) {
	donation, err := a.findGoodsDonation(r.Context(), r.PathValue("id"), actor)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "donation not found")
		return
	}
	if err != nil {
		log.Printf("get goods donation: %v", err)
		writeError(w, http.StatusInternalServerError, "could not retrieve donation")
		return
	}
	writeJSON(w, http.StatusOK, donation)
}

func (a *application) findGoodsDonation(ctx context.Context, id string, actor identity) (goodsDonation, error) {
	query := `SELECT ` + goodsColumns + ` FROM goods_donations WHERE id=$1 AND donor_id=$2`
	if actor.role == roleOrganization {
		query = `SELECT ` + goodsColumns + ` FROM goods_donations WHERE id=$1 AND organization_id=$2`
	}
	return scanGoods(a.db.QueryRowContext(ctx, query, id, actor.id))
}

func (a *application) cancelGoodsDonation(w http.ResponseWriter, r *http.Request, actor identity) {
	result, err := a.db.ExecContext(r.Context(), `UPDATE goods_donations
SET status='cancelled', updated_at=NOW() WHERE id=$1 AND donor_id=$2 AND status='pending'`, r.PathValue("id"), actor.id)
	if err != nil {
		log.Printf("cancel goods donation: %v", err)
		writeError(w, http.StatusInternalServerError, "could not cancel donation")
		return
	}
	changed, err := result.RowsAffected()
	if err != nil {
		log.Printf("check cancelled goods donation: %v", err)
		writeError(w, http.StatusInternalServerError, "could not cancel donation")
		return
	}
	if changed == 0 {
		a.writeDonationMutationError(w, r, r.PathValue("id"), actor, "donor_id")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

func (a *application) verifyGoodsDonation(w http.ResponseWriter, r *http.Request, actor identity) {
	var input struct {
		Status string `json:"status"`
		Notes  string `json:"notes"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if input.Status != "verified" && input.Status != "rejected" {
		writeError(w, http.StatusBadRequest, "status must be verified or rejected")
		return
	}
	result, err := a.db.ExecContext(r.Context(), `UPDATE goods_donations
SET status=$1, verification_notes=$2, updated_at=NOW()
WHERE id=$3 AND organization_id=$4 AND status='pending'`,
		input.Status, input.Notes, r.PathValue("id"), actor.id)
	if err != nil {
		log.Printf("verify goods donation: %v", err)
		writeError(w, http.StatusInternalServerError, "could not verify donation")
		return
	}
	changed, err := result.RowsAffected()
	if err != nil {
		log.Printf("check verified goods donation: %v", err)
		writeError(w, http.StatusInternalServerError, "could not verify donation")
		return
	}
	if changed == 0 {
		a.writeDonationMutationError(w, r, r.PathValue("id"), actor, "organization_id")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": input.Status})
}

func (a *application) writeDonationMutationError(w http.ResponseWriter, r *http.Request, id string, actor identity, ownerColumn string) {
	var status string
	err := a.db.QueryRowContext(r.Context(), `SELECT status FROM goods_donations WHERE id=$1 AND `+ownerColumn+`=$2`, id, actor.id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "donation not found")
		return
	}
	if err != nil {
		log.Printf("check goods donation status: %v", err)
		writeError(w, http.StatusInternalServerError, "could not update donation")
		return
	}
	writeError(w, http.StatusConflict, "only pending donations can be updated")
}

func scanGoods(row interface{ Scan(...any) error }) (goodsDonation, error) {
	var donation goodsDonation
	err := row.Scan(&donation.ID, &donation.DonorID, &donation.OrganizationID, &donation.NeedID,
		&donation.DropOffLocationID, &donation.Quantity, &donation.ScheduledDeliveryAt,
		&donation.Notes, &donation.Status, &donation.VerificationNotes, &donation.CreatedAt, &donation.UpdatedAt)
	return donation, err
}

const goodsColumns = `id, donor_id, organization_id, need_id, drop_off_location_id, quantity,
scheduled_delivery_at, notes, status, verification_notes, created_at, updated_at`

func (a *application) listMoneyDonations(w http.ResponseWriter, r *http.Request, actor identity) {
	status, err := parseStatusFilter(r, "pending", "paid", "expired")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	query := `SELECT ` + moneyColumns + ` FROM money_donations WHERE donor_id=$1 AND ($2='' OR status=$2) ORDER BY created_at DESC`
	if actor.role == roleOrganization {
		query = `SELECT ` + moneyColumns + ` FROM money_donations WHERE organization_id=$1 AND ($2='' OR status=$2) ORDER BY created_at DESC`
	}
	rows, err := a.db.QueryContext(r.Context(), query, actor.id, status)
	if err != nil {
		log.Printf("list money donations: %v", err)
		writeError(w, http.StatusInternalServerError, "could not list donations")
		return
	}
	defer rows.Close()
	donations := make([]moneyDonation, 0)
	for rows.Next() {
		donation, scanErr := scanMoney(rows)
		if scanErr != nil {
			log.Printf("scan money donation: %v", scanErr)
			writeError(w, http.StatusInternalServerError, "could not read donations")
			return
		}
		donations = append(donations, donation)
	}
	if err := rows.Err(); err != nil {
		log.Printf("iterate money donations: %v", err)
		writeError(w, http.StatusInternalServerError, "could not read donations")
		return
	}
	writeJSON(w, http.StatusOK, donations)
}

func (a *application) getMoneyDonation(w http.ResponseWriter, r *http.Request, actor identity) {
	query := `SELECT ` + moneyColumns + ` FROM money_donations WHERE id=$1 AND donor_id=$2`
	if actor.role == roleOrganization {
		query = `SELECT ` + moneyColumns + ` FROM money_donations WHERE id=$1 AND organization_id=$2`
	}
	donation, err := scanMoney(a.db.QueryRowContext(r.Context(), query, r.PathValue("id"), actor.id))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "donation not found")
		return
	}
	if err != nil {
		log.Printf("get money donation: %v", err)
		writeError(w, http.StatusInternalServerError, "could not retrieve donation")
		return
	}
	writeJSON(w, http.StatusOK, donation)
}

func scanMoney(row interface{ Scan(...any) error }) (moneyDonation, error) {
	var donation moneyDonation
	err := row.Scan(&donation.ID, &donation.DonorID, &donation.OrganizationID, &donation.Amount,
		&donation.Message, &donation.ExternalID, &donation.InvoiceURL, &donation.Status,
		&donation.ExpiresAt, &donation.CreatedAt, &donation.UpdatedAt)
	return donation, err
}

const moneyColumns = `id, donor_id, organization_id, amount, message, external_id,
invoice_url, status, expires_at, created_at, updated_at`

type needGoodsTotal struct {
	NeedID   string `json:"need_id"`
	Quantity int64  `json:"verified_quantity"`
}

func (a *application) donationsSummary(w http.ResponseWriter, r *http.Request, actor identity) {
	var totalPaid int64
	if err := a.db.QueryRowContext(r.Context(), `SELECT COALESCE(SUM(amount),0)
FROM money_donations WHERE organization_id=$1 AND status='paid'`, actor.id).Scan(&totalPaid); err != nil {
		log.Printf("sum paid donations: %v", err)
		writeError(w, http.StatusInternalServerError, "could not calculate summary")
		return
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT need_id, COALESCE(SUM(quantity),0)
FROM goods_donations WHERE organization_id=$1 AND status='verified'
GROUP BY need_id ORDER BY need_id`, actor.id)
	if err != nil {
		log.Printf("sum verified goods donations: %v", err)
		writeError(w, http.StatusInternalServerError, "could not calculate summary")
		return
	}
	defer rows.Close()
	goods := make([]needGoodsTotal, 0)
	for rows.Next() {
		var total needGoodsTotal
		if err := rows.Scan(&total.NeedID, &total.Quantity); err != nil {
			log.Printf("read verified goods total: %v", err)
			writeError(w, http.StatusInternalServerError, "could not read summary")
			return
		}
		goods = append(goods, total)
	}
	if err := rows.Err(); err != nil {
		log.Printf("iterate verified goods totals: %v", err)
		writeError(w, http.StatusInternalServerError, "could not read summary")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"organization_id": actor.id,
		"total_paid":      totalPaid,
		"goods_by_need":   goods,
	})
}

func parseAmount(value string) (int64, error) {
	return strconv.ParseInt(value, 10, 64)
}
