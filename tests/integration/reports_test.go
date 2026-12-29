package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gatra-budget-backend/models"
	"gatra-budget-backend/routes"

	"github.com/gofiber/fiber/v2"
)

// reportPaths are every route under /api/reports, all of which must be
// admin-only.
var reportPaths = []string{
	"/api/reports/projects-summary",
	"/api/reports/monthly",
	"/api/reports/operational-summary",
}

// authedGet performs a GET with a Bearer token against the real middleware.
func authedGet(t *testing.T, a *fiber.App, path, token string) *http.Response {
	t.Helper()

	req := httptest.NewRequest("GET", path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.Test(req)
	if err != nil {
		t.Fatalf("GET %s failed: %v", path, err)
	}
	return resp
}

// TestReportRoutesAdminOnlyOverRealJWT drives the full routes.Setup wiring with
// real logins and real signed tokens: a plain user must get 403 on every
// /api/reports route, an admin must get 200. This is the server-side gate that
// keeps remaining budget and margin from leaking to non-admins.
func TestReportRoutesAdminOnlyOverRealJWT(t *testing.T) {
	tx := withTx(t)

	newTestUser(t, tx, "reports-admin@gatrahitawasana.com", "admin")
	newTestUser(t, tx, "reports-user@gatrahitawasana.com", "user")

	a := app()
	routes.Setup(a)

	userToken := loginAndGetToken(t, a, "reports-user@gatrahitawasana.com")
	adminToken := loginAndGetToken(t, a, "reports-admin@gatrahitawasana.com")

	for _, path := range reportPaths {
		t.Run("user is forbidden: "+path, func(t *testing.T) {
			resp := authedGet(t, a, path, userToken)
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("expected 403 for non-admin, got %d: %s", resp.StatusCode, readRawBody(t, resp))
			}
		})

		t.Run("admin is allowed: "+path, func(t *testing.T) {
			resp := authedGet(t, a, path, adminToken)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("expected 200 for admin, got %d: %s", resp.StatusCode, readRawBody(t, resp))
			}
		})
	}

	t.Run("project summary is forbidden for non-admin", func(t *testing.T) {
		project, _ := newTestProject(t, tx)
		resp := authedGet(t, a, "/api/reports/projects/"+project.ID.String()+"/summary", userToken)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for non-admin, got %d: %s", resp.StatusCode, readRawBody(t, resp))
		}
	})

	t.Run("plain project payload never carries remaining budget or margin", func(t *testing.T) {
		project, _ := newTestProject(t, tx)
		resp := authedGet(t, a, "/api/projects/"+project.ID.String(), userToken)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for GET project, got %d: %s", resp.StatusCode, readRawBody(t, resp))
		}

		raw := readRawBody(t, resp)
		for _, forbidden := range []string{"remaining_budget", "profit_margin", "absorption_pct"} {
			if strings.Contains(raw, forbidden) {
				t.Fatalf("plain project payload leaked %q: %s", forbidden, raw)
			}
		}
	})
}

// TestReportTotalsAgainstRealDB checks the arithmetic against real Postgres
// aggregation: SUM by project, the 80% absorption threshold, profit margin as
// the sum of invoice fees, and the monthly report's per-source grouping.
func TestReportTotalsAgainstRealDB(t *testing.T) {
	tx := withTx(t)
	newTestUser(t, tx, "reports-totals@gatrahitawasana.com", "admin")

	project, costType := newTestProject(t, tx)
	// newTestProject sets nilai_pekerjaan to 1,000,000,000.

	for _, row := range []struct {
		month  string
		amount float64
	}{
		{"2026-01", 400_000_000},
		{"2026-02", 450_000_000},
	} {
		month := row.month
		transaction := models.Transaction{
			ProjectID:        project.ID,
			CostTypeID:       costType.ID,
			TanggalTransaksi: models.Date{Time: mustParseDate(t, month+"-15")},
			BulanRealisasi:   &month,
			JumlahRealisasi:  row.amount,
		}
		if err := tx.Create(&transaction).Error; err != nil {
			t.Fatalf("failed to create transaction: %v", err)
		}
	}

	bayar := models.Date{Time: mustParseDate(t, "2026-02-20")}
	received := 500_000_000.0 // paid in full, no deductions
	for _, inv := range []models.Invoice{
		{NoInvoice: "INV-R-1", NamaInvoice: "Termin 1", TglTagihan: models.Date{Time: mustParseDate(t, "2026-01-10")},
			TglBayar: &bayar, Status: models.InvoiceStatusKliring, Nilai: 500_000_000, NilaiPenerimaan: &received, ManajemenFee: 40_000_000},
		{NoInvoice: "INV-R-2", NamaInvoice: "Termin 2", TglTagihan: models.Date{Time: mustParseDate(t, "2026-02-10")},
			Status: models.InvoiceStatusSubmit, Nilai: 300_000_000, ManajemenFee: 20_000_000},
	} {
		inv.ProjectID = project.ID
		inv.MetodePembayaran = models.PaymentMethodKontrak
		inv.PeriodeTagihan = models.MonthList{inv.TglTagihan.Time.Format("2006-01")}
		if err := tx.Create(&inv).Error; err != nil {
			t.Fatalf("failed to create invoice: %v", err)
		}
	}

	a := app()
	routes.Setup(a)
	token := loginAndGetToken(t, a, "reports-totals@gatrahitawasana.com")

	t.Run("project summary: remaining budget, absorption alert, margin from invoice fees", func(t *testing.T) {
		resp := authedGet(t, a, "/api/reports/projects/"+project.ID.String()+"/summary", token)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", resp.StatusCode, readRawBody(t, resp))
		}

		summary := readBody(t, resp)["project_summary"].(map[string]any)
		assertFloat(t, summary, "total_realisasi", 850_000_000)
		assertFloat(t, summary, "remaining_budget", 150_000_000)
		assertFloat(t, summary, "absorption_pct", 85)
		if summary["absorption_alert"] != true {
			t.Fatalf("expected absorption_alert at 85%%, got %v", summary["absorption_alert"])
		}
		assertFloat(t, summary, "total_invoice", 800_000_000)
		assertFloat(t, summary, "total_kliring", 500_000_000)
		assertFloat(t, summary, "total_outstanding", 300_000_000)
		assertFloat(t, summary, "profit_margin", 60_000_000)
	})

	t.Run("monthly report groups each source by its own month", func(t *testing.T) {
		resp := authedGet(t, a, "/api/reports/monthly?year=2026&project_id="+project.ID.String(), token)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", resp.StatusCode, readRawBody(t, resp))
		}

		body := readBody(t, resp)
		rows := body["rows"].([]any)
		if len(rows) != 12 {
			t.Fatalf("expected 12 monthly rows, got %d", len(rows))
		}

		jan := rows[0].(map[string]any)
		assertFloat(t, jan, "pengeluaran", 400_000_000)
		assertFloat(t, jan, "tagihan", 500_000_000)
		assertFloat(t, jan, "penerimaan", 0) // billed in January, paid in February

		feb := rows[1].(map[string]any)
		assertFloat(t, feb, "pengeluaran", 450_000_000)
		assertFloat(t, feb, "tagihan", 300_000_000)
		assertFloat(t, feb, "penerimaan", 500_000_000)
		assertFloat(t, feb, "manajemen_fee", 40_000_000) // only the Kliring invoice's fee
		assertFloat(t, feb, "selisih", 50_000_000)

		totals := body["totals"].(map[string]any)
		assertFloat(t, totals, "pengeluaran", 850_000_000)
		assertFloat(t, totals, "penerimaan", 500_000_000)
	})
}

// TestMonthlyReportPeriodeBasis checks the two bases of the monthly report
// against real Postgres: kas places an invoice by its billing and payment dates,
// periode places it in every month of periode_tagihan (an SPR invoice counts in
// each of its months).
func TestMonthlyReportPeriodeBasis(t *testing.T) {
	tx := withTx(t)
	newTestUser(t, tx, "reports-periode@gatrahitawasana.com", "admin")

	project, _ := newTestProject(t, tx)

	bayar := models.Date{Time: mustParseDate(t, "2026-04-05")}
	received := 98_000_000.0
	for _, inv := range []models.Invoice{
		// Billed in March for January's period, paid in April with a 2jt PPh gap.
		{NoInvoice: "INV-P-1", NamaInvoice: "Kontrak Jan", TglTagihan: models.Date{Time: mustParseDate(t, "2026-03-10")},
			PeriodeTagihan: models.MonthList{"2026-01"}, MetodePembayaran: models.PaymentMethodKontrak,
			TglBayar: &bayar, Status: models.InvoiceStatusKliring, Nilai: 100_000_000, NilaiPenerimaan: &received,
			ManajemenFee: 10_000_000},
		// SPR advance billed in March, covering January to March, still Submit.
		{NoInvoice: "INV-P-2", NamaInvoice: "SPR Q1", TglTagihan: models.Date{Time: mustParseDate(t, "2026-03-10")},
			PeriodeTagihan: models.MonthList{"2026-01", "2026-02", "2026-03"}, MetodePembayaran: models.PaymentMethodSPR,
			Status: models.InvoiceStatusSubmit, Nilai: 30_000_000, ManajemenFee: 3_000_000},
	} {
		inv.ProjectID = project.ID
		if err := tx.Create(&inv).Error; err != nil {
			t.Fatalf("failed to create invoice: %v", err)
		}
	}

	a := app()
	routes.Setup(a)
	token := loginAndGetToken(t, a, "reports-periode@gatrahitawasana.com")

	rowsOf := func(t *testing.T, path string) []any {
		t.Helper()
		resp := authedGet(t, a, path, token)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", resp.StatusCode, readRawBody(t, resp))
		}
		return readBody(t, resp)["rows"].([]any)
	}

	t.Run("kas places billing by tgl_tagihan and receipts by tgl_bayar", func(t *testing.T) {
		rows := rowsOf(t, "/api/reports/monthly?year=2026&project_id="+project.ID.String())

		jan := rows[0].(map[string]any)
		assertFloat(t, jan, "tagihan", 0)
		assertFloat(t, jan, "penerimaan", 0)

		mar := rows[2].(map[string]any)
		assertFloat(t, mar, "tagihan", 130_000_000) // both invoices billed in March

		apr := rows[3].(map[string]any)
		assertFloat(t, apr, "penerimaan", 98_000_000)
		assertFloat(t, apr, "potongan", 2_000_000)
		assertFloat(t, apr, "ppn", 0)
		assertFloat(t, apr, "manajemen_fee", 10_000_000)
	})

	t.Run("periode places each invoice in its periode_tagihan months", func(t *testing.T) {
		rows := rowsOf(t, "/api/reports/monthly?year=2026&basis=periode&project_id="+project.ID.String())

		jan := rows[0].(map[string]any)
		assertFloat(t, jan, "tagihan", 130_000_000) // Kontrak Jan + full SPR
		assertFloat(t, jan, "penerimaan", 98_000_000)
		assertFloat(t, jan, "potongan", 2_000_000)
		assertFloat(t, jan, "manajemen_fee", 10_000_000)

		feb := rows[1].(map[string]any)
		assertFloat(t, feb, "tagihan", 30_000_000) // SPR counts again, in full
		assertFloat(t, feb, "penerimaan", 0)

		mar := rows[2].(map[string]any)
		assertFloat(t, mar, "tagihan", 30_000_000)

		apr := rows[3].(map[string]any)
		assertFloat(t, apr, "tagihan", 0)
		assertFloat(t, apr, "penerimaan", 0) // paid in April, but billed for January
	})

	t.Run("unknown basis is rejected", func(t *testing.T) {
		resp := authedGet(t, a, "/api/reports/monthly?year=2026&basis=lain", token)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", resp.StatusCode, readRawBody(t, resp))
		}
	})
}

// TestMonthlyReportMargin: a margin exists only for a month whose bill was
// received in full, and its totals leave the other months out.
func TestMonthlyReportMargin(t *testing.T) {
	tx := withTx(t)
	newTestUser(t, tx, "reports-margin@gatrahitawasana.com", "admin")
	project, costType := newTestProject(t, tx)

	bayar := models.Date{Time: mustParseDate(t, "2031-06-05")}
	invoice := func(no, month string, nilai, penerimaan, ppn float64) {
		t.Helper()
		inv := models.Invoice{ProjectID: project.ID, NoInvoice: no, NamaInvoice: no,
			TglTagihan:     models.Date{Time: mustParseDate(t, month+"-10")},
			PeriodeTagihan: models.MonthList{month}, MetodePembayaran: models.PaymentMethodKontrak,
			TglBayar: &bayar, Status: models.InvoiceStatusKliring,
			Nilai: nilai, NilaiPenerimaan: &penerimaan, NilaiPPN: ppn}
		if err := tx.Create(&inv).Error; err != nil {
			t.Fatalf("failed to create invoice: %v", err)
		}
	}
	invoice("INV-M-1", "2031-01", 100_000_000, 100_000_000, 0)   // received in full
	invoice("INV-M-2", "2031-02", 50_000_000, 49_000_000, 0)     // deduction
	invoice("INV-M-3", "2031-03", 9_990_000, 9_000_000, 990_000) // PPN

	for _, month := range []string{"2031-01", "2031-02"} {
		month := month
		operationalType := models.OperationalCostType{NamaBiaya: "Margin " + month}
		if err := tx.Create(&operationalType).Error; err != nil {
			t.Fatalf("failed to create operational cost type: %v", err)
		}
		if err := tx.Create(&models.Transaction{ProjectID: project.ID, CostTypeID: costType.ID, BulanRealisasi: &month, JumlahRealisasi: 60_000_000,
			TanggalTransaksi: models.Date{Time: mustParseDate(t, month+"-15")}}).Error; err != nil {
			t.Fatalf("failed to create transaction: %v", err)
		}
		if err := tx.Create(&models.CostOperation{OperationalCostTypeID: operationalType.ID, BulanRealisasi: &month, Jumlah: 50_000_000,
			TanggalTransaksi: models.Date{Time: mustParseDate(t, month+"-15")}}).Error; err != nil {
			t.Fatalf("failed to create cost operation: %v", err)
		}
	}

	a := app()
	routes.Setup(a)
	token := loginAndGetToken(t, a, "reports-margin@gatrahitawasana.com")
	resp := authedGet(t, a, "/api/reports/monthly?year=2031&basis=periode", token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, readRawBody(t, resp))
	}
	body := readBody(t, resp)
	rows := body["rows"].([]any)

	for name, m := range map[string]map[string]any{
		"full month": rows[0].(map[string]any),
		"totals":     body["totals"].(map[string]any),
	} {
		t.Run(name, func(t *testing.T) {
			assertFloat(t, m, "margin", 40_000_000)
			assertFloat(t, m, "margin_pct", 40)
			assertFloat(t, m, "selisih_operasional", -10_000_000)
			assertFloat(t, m, "selisih_operasional_pct", -10)
		})
	}

	// Deduction, PPN and nothing billed.
	for _, i := range []int{1, 2, 3} {
		row := rows[i].(map[string]any)
		for _, key := range []string{"margin", "margin_pct", "selisih_operasional", "selisih_operasional_pct"} {
			if v, present := row[key]; !present || v != nil {
				t.Errorf("row %d: expected %s to be null, got %v", i, key, v)
			}
		}
	}
}

// loginAndGetToken logs in through the real login route for a user created in
// the test transaction, and returns the signed token.
func loginAndGetToken(t *testing.T, a *fiber.App, email string) string {
	t.Helper()

	body, _ := json.Marshal(map[string]string{"email": email, "password": "Integration123!"})
	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.Test(req)
	if err != nil {
		t.Fatalf("login request failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login as %s failed with %d: %s", email, resp.StatusCode, readRawBody(t, resp))
	}

	token, _ := readBody(t, resp)["token"].(string)
	if token == "" {
		t.Fatalf("no token in login response for %s", email)
	}
	return token
}

// assertFloat fails unless the named JSON field equals want.
func assertFloat(t *testing.T, m map[string]any, key string, want float64) {
	t.Helper()

	got, ok := m[key].(float64)
	if !ok {
		t.Fatalf("expected %s to be a number, got %v", key, m[key])
	}
	if got != want {
		t.Fatalf("%s: expected %v, got %v", key, want, got)
	}
}
