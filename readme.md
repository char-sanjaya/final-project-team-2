# Donation Service

Go REST microservice for goods and money donations. The API follows the endpoints in the team contract, with `organization_id` added to goods-donation creation so the service can scope a donation to its receiving organization.

## Requirements

- Go 1.22+ (local run), or Docker with Compose
- PostgreSQL reachable from the service
- Xendit secret API key and callback verification token

## Configure and run

Copy `.env.example` to `.env`, update the values, then run:

```powershell
docker compose up --build
```

Compose runs only the donation-service container. It expects PostgreSQL to be provided separately. From Docker Desktop on Windows, `host.docker.internal` in the example database URL connects to a PostgreSQL instance running on the host. The service creates its tables and indexes on startup.

To run without Docker, set the same environment variables and run `go run .`.

Open Swagger UI at [http://localhost:8083/swagger/](http://localhost:8083/swagger/) or the OpenAPI definition at [http://localhost:8083/openapi.yaml](http://localhost:8083/openapi.yaml).

## Authentication

All donation endpoints require `Authorization: Bearer <token>`. Configure JSON maps from actor IDs to unique tokens in `DONOR_TOKENS_JSON` and `ORGANIZATION_TOKENS_JSON`. The token determines both role and actor ID; list, detail, cancel, and verification operations are scoped to that actor. Keep real tokens in `.env` or a secret manager, never in source control.

`GET /healthz`, Swagger UI/spec, and the Xendit callback endpoint do not use bearer auth. The callback validates `x-callback-token` against `XENDIT_CALLBACK_TOKEN`.

## Endpoints

- Goods: create, list by optional `status`, view own/recipient details, cancel while pending, and organization verify/reject while pending.
- Money: create a Xendit invoice, list/filter and view own/recipient donations.
- Summary: organization-scoped total of paid money donations plus verified goods quantities grouped by `need_id`.
- Payments: Xendit callback updates pending donations to paid or expired.
- Expiration: a five-minute worker expires overdue pending invoices. To notify the donor, configure `NOTIFICATION_WEBHOOK_URL`; it receives `money_donation.expired` with `donor_id` and `donation_id`. Without this integration the worker logs that the notification was not sent.

Money donations currently have organization-level attribution; the supplied contract does not include `need_id` for money donations, so their paid totals cannot be split by need.

## Example requests

```powershell
curl.exe -H "Authorization: Bearer replace-with-a-long-random-donor-token" `
  -H "Content-Type: application/json" `
  -d '{"organization_id":"organization-001","need_id":"need-42","drop_off_location_id":"location-7","quantity":3,"scheduled_delivery_at":"2026-12-31T09:00:00+07:00","notes":"Buku tulis"}' `
  http://localhost:8083/goods-donations
```

```powershell
curl.exe -H "Authorization: Bearer replace-with-a-long-random-donor-token" `
  -H "Content-Type: application/json" `
  -d '{"organization_id":"organization-001","amount":50000,"message":"Semoga bermanfaat"}' `
  http://localhost:8083/money-donations
```
