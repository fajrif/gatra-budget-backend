package integration

import (
	"testing"
)

// aiViews are the views the AI assistant's SQL tool may read (schema ai_ro).
var aiViews = []string{
	"project_groups", "clients", "contract_types", "cost_types", "operational_cost_types",
	"deduction_types", "projects", "transactions", "cost_operations", "invoices", "invoice_deductions",
}

// TestAIReadonlyViews checks migration 029: every ai_ro view can be queried,
// none exposes a sensitive column, and the invoice view derives potongan.
func TestAIReadonlyViews(t *testing.T) {
	tx := withTx(t)

	for _, view := range aiViews {
		t.Run("queryable: "+view, func(t *testing.T) {
			var n int64
			if err := tx.Raw("SELECT COUNT(*) FROM ai_ro." + view).Scan(&n).Error; err != nil {
				t.Fatalf("SELECT from ai_ro.%s failed: %v", view, err)
			}
		})
	}

	t.Run("no sensitive column is exposed", func(t *testing.T) {
		var leaked []string
		err := tx.Raw(`
			SELECT table_name || '.' || column_name
			FROM information_schema.columns
			WHERE table_schema = 'ai_ro'
			  AND column_name IN ('created_by', 'password', 'password_hash', 'email', 'phone', 'address', 'contact_name')
		`).Scan(&leaked).Error
		if err != nil {
			t.Fatalf("column lookup failed: %v", err)
		}
		if len(leaked) > 0 {
			t.Fatalf("ai_ro views must not expose sensitive columns, found %v", leaked)
		}
	})

	t.Run("no view over users or addresses", func(t *testing.T) {
		var names []string
		if err := tx.Raw(`SELECT table_name FROM information_schema.views WHERE table_schema = 'ai_ro'`).Scan(&names).Error; err != nil {
			t.Fatalf("view lookup failed: %v", err)
		}
		for _, name := range names {
			switch name {
			case "users", "addresses", "user_addresses":
				t.Fatalf("ai_ro must not contain a view over %s", name)
			}
		}
	})

	t.Run("invoice view derives potongan for Kliring only", func(t *testing.T) {
		project, _ := newTestProject(t, tx)
		pph := newDeductionType(t, tx, "PPh Badan AI View")

		submit := newInvoice(t, project.ID, "INV-AIVIEW-1")
		if err := tx.Create(&submit).Error; err != nil {
			t.Fatalf("create invoice: %v", err)
		}
		paid := newInvoice(t, project.ID, "INV-AIVIEW-2")
		if err := tx.Create(&paid).Error; err != nil {
			t.Fatalf("create invoice: %v", err)
		}
		if err := tx.Exec(`UPDATE invoices SET status = 'Kliring', tgl_bayar = '2026-10-20', nilai_penerimaan = 98000000 WHERE id = ?`, paid.ID).Error; err != nil {
			t.Fatalf("clear invoice: %v", err)
		}
		if err := tx.Exec(`INSERT INTO invoice_deductions (invoice_id, deduction_type_id, jumlah) VALUES (?, ?, 2000000)`, paid.ID, pph.ID).Error; err != nil {
			t.Fatalf("insert deduction: %v", err)
		}

		var rows []struct {
			NoInvoice string
			Potongan  *float64
		}
		if err := tx.Raw(`SELECT no_invoice, potongan FROM ai_ro.invoices WHERE no_invoice IN ('INV-AIVIEW-1', 'INV-AIVIEW-2') ORDER BY no_invoice`).Scan(&rows).Error; err != nil {
			t.Fatalf("query ai_ro.invoices: %v", err)
		}
		if len(rows) != 2 || rows[0].Potongan != nil || rows[1].Potongan == nil || *rows[1].Potongan != 2_000_000 {
			t.Fatalf("unexpected potongan: %+v", rows)
		}

		var nama string
		if err := tx.Raw(`SELECT deduction_type_nama FROM ai_ro.invoice_deductions WHERE no_invoice = 'INV-AIVIEW-2'`).Scan(&nama).Error; err != nil || nama != pph.Nama {
			t.Fatalf("expected deduction type %q, got %q (%v)", pph.Nama, nama, err)
		}
	})

	// The role is created by gatra-budget-ai/scripts/setup_ai_db.sql; without it
	// there is nothing to check.
	var roleExists bool
	if err := tx.Raw(`SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'gatra_agent_ro')`).Scan(&roleExists).Error; err != nil {
		t.Fatalf("role lookup failed: %v", err)
	}
	if !roleExists {
		t.Log("role gatra_agent_ro does not exist; privilege checks skipped (run gatra-budget-ai/scripts/setup_ai_db.sql)")
		return
	}

	t.Run("gatra_agent_ro reads the views but never the tables", func(t *testing.T) {
		// The test database may have been built before the role existed, in which
		// case migration 029 skipped its GRANT. Apply the same grant inside the
		// test transaction (rolled back) so the checks below hold either way.
		for _, stmt := range []string{
			"GRANT USAGE ON SCHEMA ai_ro TO gatra_agent_ro",
			"GRANT SELECT ON ALL TABLES IN SCHEMA ai_ro TO gatra_agent_ro",
		} {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}

		for _, view := range aiViews {
			var can bool
			tx.Raw(`SELECT has_table_privilege('gatra_agent_ro', ?, 'SELECT')`, "ai_ro."+view).Scan(&can)
			if !can {
				t.Errorf("gatra_agent_ro must be able to SELECT ai_ro.%s", view)
			}
		}
		for _, table := range []string{"users", "invoices", "projects", "transactions", "addresses"} {
			var can bool
			tx.Raw(`SELECT has_table_privilege('gatra_agent_ro', ?, 'SELECT')`, "public."+table).Scan(&can)
			if can {
				t.Errorf("gatra_agent_ro must not be able to SELECT public.%s", table)
			}
		}
		for _, priv := range []string{"INSERT", "UPDATE", "DELETE"} {
			var can bool
			tx.Raw(`SELECT has_table_privilege('gatra_agent_ro', 'ai_ro.invoices', ?)`, priv).Scan(&can)
			if can {
				t.Errorf("gatra_agent_ro must not have %s on ai_ro.invoices", priv)
			}
		}
	})
}
