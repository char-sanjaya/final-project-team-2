package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCreateXenditInvoiceUsesConfiguredCredentialsAndFields(t *testing.T) {
	expiry := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v2/invoices" {
			t.Errorf("request = %s %s, want POST /v2/invoices", r.Method, r.URL.Path)
		}
		wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("test-api-key:"))
		if got := r.Header.Get("Authorization"); got != wantAuth {
			t.Errorf("Authorization = %q, want %q", got, wantAuth)
		}
		var payload xenditInvoiceRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if payload.ExternalID != "money-donation-1" || payload.Amount != 25000 || payload.InvoiceDuration != 86400 {
			t.Errorf("unexpected invoice request: %+v", payload)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(xenditInvoiceResponse{
			InvoiceURL: "https://checkout.example/invoice-1",
			ExpiresAt:  expiry,
		})
	}))
	defer server.Close()

	app := &application{
		xenditAPIKey: "test-api-key",
		xenditAPIURL: server.URL,
		httpClient:   server.Client(),
	}
	invoice, err := app.createXenditInvoice(context.Background(), "money-donation-1", createMoneyRequest{
		OrganizationID: "org-1",
		Amount:         25000,
	})
	if err != nil {
		t.Fatalf("createXenditInvoice() error = %v", err)
	}
	if invoice.InvoiceURL != "https://checkout.example/invoice-1" || !invoice.ExpiresAt.Equal(expiry) {
		t.Fatalf("invoice = %+v, want URL and expiry from provider", invoice)
	}
}
