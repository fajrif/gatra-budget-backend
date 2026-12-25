package integration

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gatra-budget-backend/routes"

	"github.com/gofiber/fiber/v2"
)

// authedJSON performs a request with a JSON body and a Bearer token against the
// real middleware.
func authedJSON(t *testing.T, a *fiber.App, method, path, body, token string) *http.Response {
	t.Helper()

	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.Test(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, path, err)
	}
	return resp
}

// TestKliringAndDeductionTypeRoutesAreWired drives routes.Setup: the Kliring
// action and the Master Potongan resource must be reachable through the real
// router (handler-level tests register their own routes, so a missing entry in
// routes.go would otherwise go unnoticed and the pages would get 404).
func TestKliringAndDeductionTypeRoutesAreWired(t *testing.T) {
	tx := withTx(t)

	newTestUser(t, tx, "wiring-admin@gatrahitawasana.com", "admin")
	newTestUser(t, tx, "wiring-user@gatrahitawasana.com", "user")

	a := app()
	routes.Setup(a)

	userToken := loginAndGetToken(t, a, "wiring-user@gatrahitawasana.com")
	adminToken := loginAndGetToken(t, a, "wiring-admin@gatrahitawasana.com")

	pph := newDeductionType(t, tx, "PPh Badan Wiring")

	t.Run("any user can list deduction types", func(t *testing.T) {
		resp := authedGet(t, a, "/api/deduction-types", userToken)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", resp.StatusCode, readRawBody(t, resp))
		}
	})

	t.Run("any user can read one deduction type", func(t *testing.T) {
		resp := authedGet(t, a, "/api/deduction-types/"+pph.ID.String(), userToken)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", resp.StatusCode, readRawBody(t, resp))
		}
	})

	t.Run("a plain user cannot create a deduction type", func(t *testing.T) {
		resp := authedJSON(t, a, "POST", "/api/deduction-types", `{"nama":"Denda Wiring User"}`, userToken)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403, got %d: %s", resp.StatusCode, readRawBody(t, resp))
		}
	})

	t.Run("an admin can create a deduction type", func(t *testing.T) {
		resp := authedJSON(t, a, "POST", "/api/deduction-types", `{"nama":"Denda Wiring Admin"}`, adminToken)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", resp.StatusCode, readRawBody(t, resp))
		}
	})

	t.Run("any user can clear and un-clear an invoice", func(t *testing.T) {
		project, _ := newTestProject(t, tx)
		inv := newInvoice(t, project.ID, "INV-WIRING-1")
		if err := tx.Create(&inv).Error; err != nil {
			t.Fatalf("create invoice: %v", err)
		}
		path := "/api/invoices/" + inv.ID.String() + "/kliring"

		// 98jt received + 2jt PPh = 100jt nilai.
		resp := authedJSON(t, a, "PUT", path, kliringBody("2026-10-25", 98_000_000, pph.ID.String(), 2_000_000), userToken)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for PUT kliring, got %d: %s", resp.StatusCode, readRawBody(t, resp))
		}

		resp = authedJSON(t, a, "DELETE", path, "", userToken)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for DELETE kliring, got %d: %s", resp.StatusCode, readRawBody(t, resp))
		}
	})
}
