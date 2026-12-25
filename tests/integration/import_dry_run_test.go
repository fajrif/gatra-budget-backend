package integration

import (
	"net/http"
	"testing"

	"gatra-budget-backend/models"
)

// TestImportDryRunSavesNothing checks ?dry_run=true on every import endpoint:
// the rows are validated and written inside a transaction that is always
// rolled back, so the response reports what would be created or updated while
// the tables stay unchanged. The AI assistant relies on it to check a converted
// file before the user commits it.
func TestImportDryRunSavesNothing(t *testing.T) {
	tx := withTx(t)
	project, costType := newTestProject(t, tx)
	opType := models.OperationalCostType{NamaBiaya: "Konsumsi Dry Run"}
	if err := tx.Create(&opType).Error; err != nil {
		t.Fatal(err)
	}
	a := importApp()

	t.Run("projects: reports created and updated, saves nothing", func(t *testing.T) {
		// One row matches the existing project (update), one is new (create).
		existing := validProjectRow(2, project.NoSP2K)
		existing["judul_pekerjaan"] = "Judul Dry Run"
		before := countRows(t, &models.Project{})

		status, body := postImport(t, a, "/projects/import?dry_run=true",
			[]map[string]any{existing, validProjectRow(3, "DRY-NEW-1")})
		if status != http.StatusOK || body["created"] != float64(1) || body["updated"] != float64(1) || body["dry_run"] != true {
			t.Fatalf("expected 1 created + 1 updated in dry run, got %d: %v", status, body)
		}
		if after := countRows(t, &models.Project{}); after != before {
			t.Fatalf("dry run must save nothing: %d -> %d", before, after)
		}
		var stored models.Project
		tx.First(&stored, "id = ?", project.ID)
		if stored.JudulPekerjaan == "Judul Dry Run" {
			t.Fatalf("dry run must not update the existing project")
		}
	})

	t.Run("projects: validation errors are still a 422", func(t *testing.T) {
		bad := validProjectRow(2, "DRY-BAD-1")
		bad["nilai_pekerjaan"] = "abc"
		status, body := postImport(t, a, "/projects/import?dry_run=true", []map[string]any{bad})
		if status != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422, got %d: %v", status, body)
		}
		if _, ok := importErrorsOf(t, body)["2:nilai_pekerjaan"]; !ok {
			t.Fatalf("expected an error for 2:nilai_pekerjaan, got %v", body)
		}
	})

	t.Run("transactions: saves nothing", func(t *testing.T) {
		before := countRows(t, &models.Transaction{})
		row := map[string]any{
			"row": 2, "no_sp2k": project.NoSP2K, "cost_type": costType.NamaBiaya,
			"tanggal_transaksi": "2026-03-15", "jumlah_realisasi": "2500000",
		}
		status, body := postImport(t, a, "/transactions/import?dry_run=true", []map[string]any{row})
		if status != http.StatusOK || body["created"] != float64(1) || body["dry_run"] != true {
			t.Fatalf("expected 1 created in dry run, got %d: %v", status, body)
		}
		if after := countRows(t, &models.Transaction{}); after != before {
			t.Fatalf("dry run must save nothing: %d -> %d", before, after)
		}
	})

	t.Run("invoices: saves nothing, including Kliring deductions", func(t *testing.T) {
		pph := newDeductionType(t, tx, "PPh Badan Dry Run")
		beforeInvoices := countRows(t, &models.Invoice{})
		beforeDeductions := countRows(t, &models.InvoiceDeduction{})
		row := map[string]any{
			"row": 2, "no_sp2k": project.NoSP2K, "no_invoice": "INV-DRY-1", "nama_invoice": "Termin",
			"tgl_tagihan": "2026-10-01", "status": "Kliring", "tgl_bayar": "2026-10-20",
			"nilai": "100000000", "nilai_penerimaan": "98000000", "jenis_potongan": pph.Nama,
			"metode_pembayaran": "Kontrak", "periode_tagihan": "2026-09",
		}
		status, body := postImport(t, a, "/invoices/import?dry_run=true", []map[string]any{row})
		if status != http.StatusOK || body["created"] != float64(1) || body["dry_run"] != true {
			t.Fatalf("expected 1 created in dry run, got %d: %v", status, body)
		}
		if after := countRows(t, &models.Invoice{}); after != beforeInvoices {
			t.Fatalf("dry run must save no invoice: %d -> %d", beforeInvoices, after)
		}
		if after := countRows(t, &models.InvoiceDeduction{}); after != beforeDeductions {
			t.Fatalf("dry run must save no deduction: %d -> %d", beforeDeductions, after)
		}
	})

	t.Run("cost operations: saves nothing", func(t *testing.T) {
		before := countRows(t, &models.CostOperation{})
		row := map[string]any{
			"row": 2, "operational_cost_type": opType.NamaBiaya,
			"tanggal_transaksi": "2026-03-15", "jumlah": "250000",
		}
		status, body := postImport(t, a, "/cost-operations/import?dry_run=true", []map[string]any{row})
		if status != http.StatusOK || body["created"] != float64(1) || body["dry_run"] != true {
			t.Fatalf("expected 1 created in dry run, got %d: %v", status, body)
		}
		if after := countRows(t, &models.CostOperation{}); after != before {
			t.Fatalf("dry run must save nothing: %d -> %d", before, after)
		}
	})

	t.Run("without dry_run the import still saves", func(t *testing.T) {
		before := countRows(t, &models.Project{})
		status, body := postImport(t, a, "/projects/import", []map[string]any{validProjectRow(2, "DRY-REAL-1")})
		if status != http.StatusOK || body["created"] != float64(1) || body["dry_run"] != false {
			t.Fatalf("expected 1 created, got %d: %v", status, body)
		}
		if after := countRows(t, &models.Project{}); after != before+1 {
			t.Fatalf("a real import must save the row: %d -> %d", before, after)
		}
	})
}
