package integration

import (
	"fmt"
	"net/http"
	"testing"

	"gatra-budget-backend/handlers"
	"gatra-budget-backend/models"
)

// A bill below Rp 10jt is paid with PPN included: the clearing keeps the two apart.
func TestKliringKeepsPPNApartAndCancelResetsIt(t *testing.T) {
	tx := withTx(t)
	project, _ := newTestProject(t, tx)
	inv := newInvoice(t, project.ID, "INV-PPN-1")
	inv.Nilai = 9_990_000
	if err := tx.Create(&inv).Error; err != nil {
		t.Fatalf("create invoice: %v", err)
	}
	a := kliringApp()
	path := "/invoices/" + inv.ID.String() + "/kliring"

	resp := doJSON(t, a, "PUT", path, `{"tgl_bayar":"2026-10-25","nilai_penerimaan":9000000,"nilai_ppn":990000}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, readRawBody(t, resp))
	}
	cleared := readBody(t, resp)
	if cleared["nilai_ppn"] != 990_000.0 || cleared["nilai_penerimaan"] != 9_000_000.0 {
		t.Fatalf("unexpected amounts: %v", cleared)
	}

	resp = doJSON(t, a, "DELETE", path, "")
	if back := readBody(t, resp); back["nilai_ppn"] != 0.0 {
		t.Fatalf("cancelling must reset nilai_ppn, got %v", back["nilai_ppn"])
	}
}

func TestKliringRejectsPPNFromTenMillionUp(t *testing.T) {
	tx := withTx(t)
	project, _ := newTestProject(t, tx)
	inv := newInvoice(t, project.ID, "INV-PPN-2")
	if err := tx.Create(&inv).Error; err != nil {
		t.Fatalf("create invoice: %v", err)
	}
	resp := doJSON(t, kliringApp(), "PUT", "/invoices/"+inv.ID.String()+"/kliring",
		`{"tgl_bayar":"2026-10-25","nilai_penerimaan":99000000,"nilai_ppn":1000000}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", resp.StatusCode, readRawBody(t, resp))
	}
}

func TestImportComputesPPNWhenEmpty(t *testing.T) {
	tx := withTx(t)
	project, _ := newTestProject(t, tx)
	pph := newDeductionType(t, tx, "PPh Badan")
	a := app()
	a.Post("/invoices/import", handlers.ImportInvoices)

	row := func(n int, no, extra string) string {
		return fmt.Sprintf(`{"row":%d,"no_sp2k":"%s","no_invoice":"%s","nama_invoice":"Tagihan",
			"tgl_tagihan":"2026-10-01","tgl_bayar":"2026-10-25","status":"Kliring","metode_pembayaran":"Kontrak",
			"periode_tagihan":"2026-10","nilai":"9990000"%s}`, n, project.NoSP2K, no, extra)
	}
	body := `{"rows":[` + row(2, "INV-PPN-AUTO", "") + `,` +
		row(3, "INV-PPN-CUT", `,"nilai_penerimaan":"8820000","jenis_potongan":"`+pph.Nama+`"`) + `,` +
		row(4, "INV-PPN-NONE", `,"nilai_ppn":"0"`) + `]}`
	resp := doJSON(t, a, "POST", "/invoices/import", body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, readRawBody(t, resp))
	}

	want := map[string][2]float64{ // penerimaan, ppn
		"INV-PPN-AUTO": {9_000_000, 990_000},
		"INV-PPN-CUT":  {8_820_000, 990_000},
		"INV-PPN-NONE": {9_990_000, 0},
	}
	for no, amounts := range want {
		var stored models.Invoice
		if err := tx.Preload("Deductions").First(&stored, "no_invoice = ?", no).Error; err != nil {
			t.Fatalf("%s: %v", no, err)
		}
		if stored.NilaiPenerimaan == nil || *stored.NilaiPenerimaan != amounts[0] || stored.NilaiPPN != amounts[1] {
			t.Errorf("%s: got penerimaan %v, ppn %v", no, stored.NilaiPenerimaan, stored.NilaiPPN)
		}
		if no == "INV-PPN-CUT" && (len(stored.Deductions) != 1 || stored.Deductions[0].Jumlah != 180_000) {
			t.Errorf("%s: expected one potongan of 180000, got %+v", no, stored.Deductions)
		}
	}

	// The full payment typed as nilai_penerimaan would count the PPN twice.
	resp = doJSON(t, a, "POST", "/invoices/import", `{"rows":[`+row(2, "INV-PPN-FULL", `,"nilai_penerimaan":"9990000"`)+`]}`)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d: %s", resp.StatusCode, readRawBody(t, resp))
	}
}

// PPN is reported apart: not a potongan, and not part of selisih.
func TestReportsAndAIViewSeparatePPN(t *testing.T) {
	tx := withTx(t)
	project, _ := newTestProject(t, tx)
	inv := newInvoice(t, project.ID, "INV-PPN-R")
	inv.Nilai = 9_990_000
	if err := tx.Create(&inv).Error; err != nil {
		t.Fatalf("create invoice: %v", err)
	}
	pph := newDeductionType(t, tx, "PPh Badan")
	a := kliringApp()
	a.Get("/reports/monthly", handlers.GetMonthlyReport)
	a.Get("/reports/projects/:id/summary", handlers.GetProjectSummaryReport)

	resp := doJSON(t, a, "PUT", "/invoices/"+inv.ID.String()+"/kliring",
		`{"tgl_bayar":"2026-10-25","nilai_penerimaan":8820000,"nilai_ppn":990000,
		"potongan":[{"deduction_type_id":"`+pph.ID.String()+`","jumlah":180000}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, readRawBody(t, resp))
	}

	for _, basis := range []string{"kas", "periode"} {
		resp = doJSON(t, a, "GET", "/reports/monthly?year=2026&basis="+basis+"&project_id="+project.ID.String(), "")
		oct := readBody(t, resp)["rows"].([]any)[9].(map[string]any)
		assertFloat(t, oct, "penerimaan", 8_820_000)
		assertFloat(t, oct, "ppn", 990_000)
		assertFloat(t, oct, "penerimaan_ppn", 9_810_000)
		assertFloat(t, oct, "potongan", 180_000)
		assertFloat(t, oct, "selisih", 8_820_000)
	}

	resp = doJSON(t, a, "GET", "/reports/projects/"+project.ID.String()+"/summary", "")
	summary := readBody(t, resp)["project_summary"].(map[string]any)
	assertFloat(t, summary, "total_ppn", 990_000)
	assertFloat(t, summary, "total_potongan", 180_000)

	var view struct{ Potongan, NilaiPpn float64 }
	if err := tx.Raw(`SELECT potongan, nilai_ppn FROM ai_ro.invoices WHERE no_invoice = 'INV-PPN-R'`).Scan(&view).Error; err != nil {
		t.Fatalf("read view: %v", err)
	}
	if view.Potongan != 180_000 || view.NilaiPpn != 990_000 {
		t.Fatalf("unexpected view row: %+v", view)
	}
}
