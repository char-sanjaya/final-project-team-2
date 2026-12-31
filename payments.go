package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

func (a *application) createMoneyDonation(w http.ResponseWriter, r *http.Request, actor identity) {
	var input createMoneyRequest
	if !decodeJSON(w, r, &input) {
		return
	}
	if err := a.validateMoneyInput(input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	id, err := newID()
	if err != nil {
		log.Printf("create money donation ID: %v", err)
		writeError(w, http.StatusInternalServerError, "could not create donation")
		return
	}
	externalID := "money-donation-" + id
	invoice, err := a.createMidtransTransaction(r.Context(), externalID, input)
	if err != nil {
		log.Printf("create Midtrans transaction: %v", err)
		writeError(w, http.StatusBadGateway, "payment provider could not create an invoice")
		return
	}

	donation, err := scanMoney(a.db.QueryRowContext(r.Context(), `INSERT INTO money_donations
(id, donor_id, organization_id, amount, message, external_id, invoice_url, expires_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
RETURNING `+moneyColumns, id, actor.id, strings.TrimSpace(input.OrganizationID), input.Amount,
		input.Message, externalID, invoice.RedirectURL, invoice.ExpiresAt))
	if err != nil {
		log.Printf("save money donation after invoice creation (external_id=%s): %v", externalID, err)
		writeError(w, http.StatusInternalServerError, "invoice was created but the donation could not be saved; contact support")
		return
	}
	writeJSON(w, http.StatusCreated, donation)
}

func (a *application) validateMoneyInput(input createMoneyRequest) error {
	if strings.TrimSpace(input.OrganizationID) == "" || input.Amount < 1 {
		return fmt.Errorf("organization_id and a positive amount are required")
	}
	return nil
}

type midtransTransactionRequest struct {
	TransactionDetails struct {
		OrderID     string `json:"order_id"`
		GrossAmount int64  `json:"gross_amount"`
	} `json:"transaction_details"`
	Expiry struct {
		StartTime string `json:"start_time"`
		Unit      string `json:"unit"`
		Duration  int    `json:"duration"`
	} `json:"expiry"`
}

type midtransTransactionResponse struct {
	RedirectURL string    `json:"redirect_url"`
	ExpiresAt   time.Time `json:"-"`
}

func (a *application) createMidtransTransaction(ctx context.Context, externalID string, input createMoneyRequest) (midtransTransactionResponse, error) {
	startedAt := time.Now()
	payload := midtransTransactionRequest{}
	payload.TransactionDetails.OrderID = externalID
	payload.TransactionDetails.GrossAmount = input.Amount
	payload.Expiry.StartTime = startedAt.Format("2006-01-02 15:04:05 -0700")
	payload.Expiry.Unit = "hour"
	payload.Expiry.Duration = 24
	body, err := json.Marshal(payload)
	if err != nil {
		return midtransTransactionResponse{}, fmt.Errorf("encode transaction request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.midtransAPIURL+"/snap/v1/transactions", bytes.NewReader(body))
	if err != nil {
		return midtransTransactionResponse{}, fmt.Errorf("build transaction request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(a.midtransServerKey+":")))
	response, err := a.httpClient.Do(req)
	if err != nil {
		return midtransTransactionResponse{}, fmt.Errorf("send transaction request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return midtransTransactionResponse{}, fmt.Errorf("Midtrans returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(body)))
	}
	var transaction midtransTransactionResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&transaction); err != nil {
		return midtransTransactionResponse{}, fmt.Errorf("decode transaction response: %w", err)
	}
	if transaction.RedirectURL == "" {
		return midtransTransactionResponse{}, fmt.Errorf("Midtrans response omitted redirect_url")
	}
	transaction.ExpiresAt = startedAt.Add(24 * time.Hour)
	return transaction, nil
}

func (a *application) paymentWebhook(w http.ResponseWriter, r *http.Request) {
	var event struct {
		OrderID           string `json:"order_id"`
		StatusCode        string `json:"status_code"`
		GrossAmount       string `json:"gross_amount"`
		SignatureKey      string `json:"signature_key"`
		TransactionStatus string `json:"transaction_status"`
		FraudStatus       string `json:"fraud_status"`
	}
	if !decodeJSON(w, r, &event) {
		return
	}
	if strings.TrimSpace(event.OrderID) == "" || strings.TrimSpace(event.StatusCode) == "" ||
		strings.TrimSpace(event.GrossAmount) == "" || strings.TrimSpace(event.SignatureKey) == "" {
		writeError(w, http.StatusBadRequest, "order_id, status_code, gross_amount, and signature_key are required")
		return
	}
	if !validMidtransSignature(event.OrderID, event.StatusCode, event.GrossAmount, event.SignatureKey, a.midtransServerKey) {
		writeError(w, http.StatusUnauthorized, "invalid Midtrans signature")
		return
	}
	status, update := midtransDonationStatus(event.TransactionStatus, event.FraudStatus)
	if !update {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	result, err := a.db.ExecContext(r.Context(), `UPDATE money_donations
SET status=$1, updated_at=NOW() WHERE external_id=$2 AND status='pending'`, status, event.OrderID)
	if err != nil {
		log.Printf("update money donation from payment callback: %v", err)
		writeError(w, http.StatusInternalServerError, "could not update payment status")
		return
	}
	changed, err := result.RowsAffected()
	if err != nil {
		log.Printf("check payment callback update: %v", err)
		writeError(w, http.StatusInternalServerError, "could not confirm payment status")
		return
	}
	if changed == 0 {
		var currentStatus string
		if err := a.db.QueryRowContext(r.Context(), `SELECT status FROM money_donations WHERE external_id=$1`,
			event.OrderID).Scan(&currentStatus); err != nil {
			writeError(w, http.StatusNotFound, "donation not found")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func validMidtransSignature(orderID, statusCode, grossAmount, signature, serverKey string) bool {
	digest := sha512.Sum512([]byte(orderID + statusCode + grossAmount + serverKey))
	expected := hex.EncodeToString(digest[:])
	return subtle.ConstantTimeCompare([]byte(signature), []byte(expected)) == 1
}

func midtransDonationStatus(transactionStatus, fraudStatus string) (string, bool) {
	switch transactionStatus {
	case "settlement":
		return "paid", true
	case "capture":
		if fraudStatus == "accept" {
			return "paid", true
		}
	case "expire":
		return "expired", true
	}
	return "", false
}

func (a *application) expireMoneyDonations(ctx context.Context) error {
	rows, err := a.db.QueryContext(ctx, `UPDATE money_donations
SET status='expired', updated_at=NOW()
WHERE status='pending' AND expires_at <= NOW()
RETURNING id, donor_id`)
	if err != nil {
		return err
	}
	type expiredDonation struct {
		id      string
		donorID string
	}
	expired := make([]expiredDonation, 0)
	for rows.Next() {
		var donation expiredDonation
		if err := rows.Scan(&donation.id, &donation.donorID); err != nil {
			rows.Close()
			return err
		}
		expired = append(expired, donation)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, donation := range expired {
		if a.notificationURL == "" {
			log.Printf("money donation %s expired; no notification webhook configured (donor_id=%s)", donation.id, donation.donorID)
			continue
		}
		if err := a.notifyExpiredDonation(ctx, donation); err != nil {
			log.Printf("notify donor about expired donation %s: %v", donation.id, err)
		}
	}
	return nil
}

func (a *application) notifyExpiredDonation(ctx context.Context, donation struct {
	id      string
	donorID string
}) error {
	payload, err := json.Marshal(map[string]string{
		"event":       "money_donation.expired",
		"donor_id":    donation.donorID,
		"donation_id": donation.id,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.notificationURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := a.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("notification endpoint returned HTTP %d", response.StatusCode)
	}
	return nil
}

func newID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		value[0:4], value[4:6], value[6:8], value[8:10], value[10:16]), nil
}
