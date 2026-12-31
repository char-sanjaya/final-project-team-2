package main

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCreateMidtransTransactionUsesConfiguredCredentialsAndFields(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/snap/v1/transactions" {
			t.Errorf("request = %s %s, want POST /snap/v1/transactions", r.Method, r.URL.Path)
		}
		wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("test-api-key:"))
		if got := r.Header.Get("Authorization"); got != wantAuth {
			t.Errorf("Authorization = %q, want %q", got, wantAuth)
		}
		var payload midtransTransactionRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if payload.TransactionDetails.OrderID != "money-donation-1" ||
			payload.TransactionDetails.GrossAmount != 25000 ||
			payload.Expiry.Unit != "hour" || payload.Expiry.Duration != 24 {
			t.Errorf("unexpected invoice request: %+v", payload)
		}
		if _, err := time.Parse("2006-01-02 15:04:05 -0700", payload.Expiry.StartTime); err != nil {
			t.Errorf("invalid Midtrans expiry start_time %q: %v", payload.Expiry.StartTime, err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(midtransTransactionResponse{RedirectURL: "https://app.sandbox.midtrans.com/snap/v2/vtweb/token"})
	}))
	defer server.Close()

	app := &application{
		midtransServerKey: "test-api-key",
		midtransAPIURL:    server.URL,
		httpClient:        server.Client(),
	}
	transaction, err := app.createMidtransTransaction(context.Background(), "money-donation-1", createMoneyRequest{
		OrganizationID: "org-1",
		Amount:         25000,
	})
	if err != nil {
		t.Fatalf("createMidtransTransaction() error = %v", err)
	}
	if transaction.RedirectURL != "https://app.sandbox.midtrans.com/snap/v2/vtweb/token" {
		t.Fatalf("transaction redirect URL = %q", transaction.RedirectURL)
	}
	if time.Until(transaction.ExpiresAt) < 23*time.Hour || time.Until(transaction.ExpiresAt) > 24*time.Hour {
		t.Fatalf("transaction expiry = %s, want approximately 24 hours from now", transaction.ExpiresAt)
	}
}

func TestValidMidtransSignature(t *testing.T) {
	orderID, statusCode, grossAmount, serverKey := "money-donation-1", "200", "25000.00", "server-secret"
	digest := sha512.Sum512([]byte(orderID + statusCode + grossAmount + serverKey))
	signature := hex.EncodeToString(digest[:])

	if !validMidtransSignature(orderID, statusCode, grossAmount, signature, serverKey) {
		t.Fatal("valid Midtrans notification signature was rejected")
	}
	if validMidtransSignature(orderID, statusCode, grossAmount, strings.ToUpper(signature), serverKey) {
		t.Fatal("non-canonical Midtrans signature was accepted")
	}
	if validMidtransSignature(orderID, statusCode, "25000", signature, serverKey) {
		t.Fatal("signature with a different gross_amount was accepted")
	}
}

func TestMidtransDonationStatus(t *testing.T) {
	tests := []struct {
		transactionStatus string
		fraudStatus       string
		wantStatus        string
		wantUpdate        bool
	}{
		{transactionStatus: "settlement", wantStatus: "paid", wantUpdate: true},
		{transactionStatus: "capture", fraudStatus: "accept", wantStatus: "paid", wantUpdate: true},
		{transactionStatus: "capture", fraudStatus: "challenge"},
		{transactionStatus: "expire", wantStatus: "expired", wantUpdate: true},
		{transactionStatus: "pending"},
	}
	for _, test := range tests {
		gotStatus, gotUpdate := midtransDonationStatus(test.transactionStatus, test.fraudStatus)
		if gotStatus != test.wantStatus || gotUpdate != test.wantUpdate {
			t.Errorf("midtransDonationStatus(%q, %q) = (%q, %t), want (%q, %t)",
				test.transactionStatus, test.fraudStatus, gotStatus, gotUpdate, test.wantStatus, test.wantUpdate)
		}
	}
}
