package handlers

import (
	"strconv"
	"time"

	"gatra-budget-backend/config"
	"gatra-budget-backend/helpers"
	"gatra-budget-backend/models"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// These report endpoints are the only place remaining budget and profit margin
// leave the server. They sit behind middleware.AdminOnly() in routes.go; the
// plain /projects, /transactions and /invoices payloads never include these
// aggregates.

// ProjectSummary is the admin-only financial view of one project. Profit
// margin is the sum of the fixed manajemen_fee across the project's invoices.
type ProjectSummary struct {
	ProjectID         uuid.UUID `json:"project_id"`
	NoSP2K            string    `json:"no_sp2k"`
	JudulPekerjaan    string    `json:"judul_pekerjaan"`
	ContractStatus    string    `json:"contract_status"`
	NilaiPekerjaan    float64   `json:"nilai_pekerjaan"`
	TotalRealisasi    float64   `json:"total_realisasi"`
	RemainingBudget   float64   `json:"remaining_budget"`
	AbsorptionPct     float64   `json:"absorption_pct"`
	AbsorptionAlert   bool      `json:"absorption_alert"`
	TotalInvoice      float64   `json:"total_invoice"`
	TotalKliring      float64   `json:"total_kliring"`    // billed amount (nilai) of Kliring invoices
	TotalPenerimaan   float64   `json:"total_penerimaan"` // amount actually received for Kliring invoices
	TotalPPN          float64   `json:"total_ppn"`        // PPN received, to be remitted by Gatra
	TotalPotongan     float64   `json:"total_potongan"`   // total_kliring - total_penerimaan - total_ppn
	TotalOutstanding  float64   `json:"total_outstanding"`
	TotalManajemenFee float64   `json:"total_manajemen_fee"`
	ProfitMargin      float64   `json:"profit_margin"`
}

// MonthlyReportRow is one calendar month of the monthly report.
type MonthlyReportRow struct {
	Month            string  `json:"month"`
	Pengeluaran      float64 `json:"pengeluaran"`       // project expenses (transactions)
	Operasional      float64 `json:"operasional"`       // operational expenses (cost_operations)
	TotalPengeluaran float64 `json:"total_pengeluaran"` // pengeluaran + operasional
	Tagihan          float64 `json:"tagihan"`
	Penerimaan       float64 `json:"penerimaan"`     // amount received without PPN (nilai_penerimaan)
	PPN              float64 `json:"ppn"`            // PPN received, to be remitted by Gatra
	PenerimaanPPN    float64 `json:"penerimaan_ppn"` // penerimaan + ppn
	Potongan         float64 `json:"potongan"`       // deductions taken at Kliring: nilai - nilai_penerimaan - nilai_ppn
	ManajemenFee     float64 `json:"manajemen_fee"`
	Selisih          float64 `json:"selisih"` // penerimaan - total_pengeluaran; PPN is tax money, not counted
	MonthlyMargin
}

// MonthlyMargin is the margin of one month, or of the months that have one.
// Every field is null when there is none: see helpers.CalculateMargin.
type MonthlyMargin struct {
	Margin                *float64 `json:"margin"`                  // penerimaan - pengeluaran (project expenses)
	MarginPct             *float64 `json:"margin_pct"`              // margin / penerimaan x 100
	SelisihOperasional    *float64 `json:"selisih_operasional"`     // margin - operasional
	SelisihOperasionalPct *float64 `json:"selisih_operasional_pct"` // selisih_operasional / penerimaan x 100
}

// newMonthlyMargin builds the margin fields from a margin, the operational
// expenses set against it and the amount received, which must be above zero.
func newMonthlyMargin(margin, operasional, penerimaan float64) MonthlyMargin {
	selisih := margin - operasional
	marginPct := margin / penerimaan * 100
	selisihPct := selisih / penerimaan * 100
	return MonthlyMargin{
		Margin:                &margin,
		MarginPct:             &marginPct,
		SelisihOperasional:    &selisih,
		SelisihOperasionalPct: &selisihPct,
	}
}

// MonthlyReportTotals sums the twelve months of the report.
type MonthlyReportTotals struct {
	Pengeluaran      float64 `json:"pengeluaran"`
	Operasional      float64 `json:"operasional"`
	TotalPengeluaran float64 `json:"total_pengeluaran"`
	Tagihan          float64 `json:"tagihan"`
	Penerimaan       float64 `json:"penerimaan"`
	PPN              float64 `json:"ppn"`
	PenerimaanPPN    float64 `json:"penerimaan_ppn"`
	Potongan         float64 `json:"potongan"`
	ManajemenFee     float64 `json:"manajemen_fee"`
	Selisih          float64 `json:"selisih"`
	MonthlyMargin
}

// realisasiTotal is one GROUP BY result row from transactions.
type realisasiTotal struct {
	ProjectID uuid.UUID
	Total     float64
}

// invoiceTotal is one GROUP BY result row from invoices, per project.
type invoiceTotal struct {
	ProjectID        uuid.UUID
	TotalInvoice     float64
	TotalKliring     float64
	TotalPenerimaan  float64
	TotalPPN         float64 `gorm:"column:total_ppn"`
	TotalOutstanding float64
	TotalFee         float64
}

// monthTotal is one GROUP BY result row keyed by "YYYY-MM".
type monthTotal struct {
	Month string
	Total float64
}

// projectRealisasiTotals returns SUM(jumlah_realisasi) keyed by project for the
// given projects. Projects with no transactions are absent from the map, which
// callers read as zero.
func projectRealisasiTotals(db *gorm.DB, projectIDs []uuid.UUID) (map[uuid.UUID]float64, error) {
	totals := make(map[uuid.UUID]float64, len(projectIDs))
	if len(projectIDs) == 0 {
		return totals, nil
	}

	var rows []realisasiTotal
	err := db.Model(&models.Transaction{}).
		Select("project_id, COALESCE(SUM(jumlah_realisasi), 0) AS total").
		Where("project_id IN ?", projectIDs).
		Group("project_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	for _, row := range rows {
		totals[row.ProjectID] = row.Total
	}
	return totals, nil
}

// projectInvoiceTotals aggregates each project's invoices in one grouped query.
// Projects without invoices are absent from the map, which callers read as zero.
func projectInvoiceTotals(db *gorm.DB, projectIDs []uuid.UUID) (map[uuid.UUID]invoiceTotal, error) {
	totals := make(map[uuid.UUID]invoiceTotal, len(projectIDs))
	if len(projectIDs) == 0 {
		return totals, nil
	}

	var rows []invoiceTotal
	err := db.Model(&models.Invoice{}).
		Select(`project_id,
			COALESCE(SUM(nilai), 0) AS total_invoice,
			COALESCE(SUM(nilai) FILTER (WHERE status = 'Kliring'), 0) AS total_kliring,
			COALESCE(SUM(nilai_penerimaan) FILTER (WHERE status = 'Kliring'), 0) AS total_penerimaan,
			COALESCE(SUM(nilai_ppn) FILTER (WHERE status = 'Kliring'), 0) AS total_ppn,
			COALESCE(SUM(nilai) FILTER (WHERE status = 'Submit'), 0) AS total_outstanding,
			COALESCE(SUM(manajemen_fee), 0) AS total_fee`).
		Where("project_id IN ?", projectIDs).
		Group("project_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	for _, row := range rows {
		totals[row.ProjectID] = row
	}
	return totals, nil
}

// buildProjectSummary applies the canonical project-level formulas to one
// project, its realized total and its invoice totals.
func buildProjectSummary(p models.Project, totalRealisasi float64, inv invoiceTotal) ProjectSummary {
	absorptionPct, absorptionAlert := helpers.CalculateAbsorption(p.NilaiPekerjaan, totalRealisasi)

	return ProjectSummary{
		ProjectID:         p.ID,
		NoSP2K:            p.NoSP2K,
		JudulPekerjaan:    p.JudulPekerjaan,
		ContractStatus:    helpers.ContractStatus(p.TanggalMulai.Time, p.TanggalSelesai.Time, time.Now()),
		NilaiPekerjaan:    p.NilaiPekerjaan,
		TotalRealisasi:    totalRealisasi,
		RemainingBudget:   helpers.CalculateRemainingBudget(p.NilaiPekerjaan, totalRealisasi),
		AbsorptionPct:     absorptionPct,
		AbsorptionAlert:   absorptionAlert,
		TotalInvoice:      inv.TotalInvoice,
		TotalKliring:      inv.TotalKliring,
		TotalPenerimaan:   inv.TotalPenerimaan,
		TotalPPN:          inv.TotalPPN,
		TotalPotongan:     inv.TotalKliring - inv.TotalPenerimaan - inv.TotalPPN,
		TotalOutstanding:  inv.TotalOutstanding,
		TotalManajemenFee: inv.TotalFee,
		ProfitMargin:      inv.TotalFee,
	}
}

// GetProjectsSummaryReport godoc
// @Summary Get remaining budget and profit margin for every project (admin only)
// @Description Per-project contract value, realized total, remaining budget, absorption (alert at 80%), invoice totals, and profit margin (sum of invoice manajemen_fee)
// @Tags Reports
// @Security BearerAuth
// @Param contract_status query string false "Filter by contract status (not_started, ongoing, expired)"
// @Param page query int false "Page number (default: 1)"
// @Param limit query int false "Items per page (default: 20)"
// @Param all query bool false "Get all records without pagination"
// @Success 200 {object} map[string]any "Project summaries with pagination"
// @Failure 403 {object} map[string]any "Admin access required"
// @Router /api/reports/projects-summary [get]
func GetProjectsSummaryReport(c *fiber.Ctx) error {
	pagination := helpers.GetPaginationParams(c)

	query := config.DB.Order("created_at DESC")
	queryCount := config.DB.Model(&models.Project{})

	if c.Query("all") == "true" {
		pagination.Limit = -1
		pagination.Offset = 0
	}

	if status := c.Query("contract_status"); status != "" {
		cond, ok := contractStatusCondition(status)
		if !ok {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "contract_status must be not_started, ongoing, or expired"})
		}
		query = query.Where(cond)
		queryCount = queryCount.Where(cond)
	}

	var projects []models.Project
	if err := query.Offset(pagination.Offset).Limit(pagination.Limit).Find(&projects).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch projects"})
	}

	projectIDs := make([]uuid.UUID, 0, len(projects))
	for _, p := range projects {
		projectIDs = append(projectIDs, p.ID)
	}
	realisasi, err := projectRealisasiTotals(config.DB, projectIDs)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to aggregate transactions"})
	}
	invoices, err := projectInvoiceTotals(config.DB, projectIDs)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to aggregate invoices"})
	}

	summaries := make([]ProjectSummary, 0, len(projects))
	for _, p := range projects {
		summaries = append(summaries, buildProjectSummary(p, realisasi[p.ID], invoices[p.ID]))
	}

	response, err := helpers.CreatePaginationResponse(queryCount, summaries, "projects_summary", pagination.Page, pagination.Limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create pagination response"})
	}

	return c.JSON(response)
}

// GetProjectSummaryReport godoc
// @Summary Get remaining budget and profit margin for one project (admin only)
// @Tags Reports
// @Security BearerAuth
// @Param id path string true "Project ID (UUID)"
// @Success 200 {object} map[string]any "Project summary"
// @Failure 403 {object} map[string]any "Admin access required"
// @Failure 404 {object} map[string]any "Project not found"
// @Router /api/reports/projects/{id}/summary [get]
func GetProjectSummaryReport(c *fiber.Ctx) error {
	var project models.Project
	if err := config.DB.Where("id = ?", c.Params("id")).First(&project).Error; err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Project not found"})
	}

	realisasi, err := projectRealisasiTotals(config.DB, []uuid.UUID{project.ID})
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to aggregate transactions"})
	}
	invoices, err := projectInvoiceTotals(config.DB, []uuid.UUID{project.ID})
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to aggregate invoices"})
	}

	return c.JSON(fiber.Map{"project_summary": buildProjectSummary(project, realisasi[project.ID], invoices[project.ID])})
}

// Bases of the monthly report's invoice columns.
const (
	reportBasisKas     = "kas"
	reportBasisPeriode = "periode"
)

// invoiceMonthTotals sums sumExpr per "YYYY-MM" over the invoices of one report
// basis. kas groups each invoice by dateCol (tgl_tagihan or tgl_bayar). periode
// counts each invoice in every month of periode_tagihan, so an SPR invoice shows
// its full value in each month it bills. kliringOnly limits the sum to Kliring.
func invoiceMonthTotals(basis, projectID, dateCol, sumExpr string, kliringOnly bool, prefix string) (map[string]float64, error) {
	q := config.DB.Model(&models.Invoice{})
	monthCol := "to_char(invoices." + dateCol + ", 'YYYY-MM')"
	if basis == reportBasisPeriode {
		q = config.DB.Table("invoices").Joins("CROSS JOIN LATERAL unnest(invoices.periode_tagihan) AS pm(month)")
		monthCol = "pm.month"
	}
	if projectID != "" {
		q = q.Where("invoices.project_id = ?", projectID)
	}
	if kliringOnly {
		q = q.Where("invoices.status = ?", models.InvoiceStatusKliring)
	}
	return monthTotals(q.
		Select(monthCol+" AS month, COALESCE(SUM("+sumExpr+"), 0) AS total").
		Where(monthCol+" LIKE ?", prefix).
		Group(monthCol))
}

// monthTotals runs one grouped query and returns totals keyed by "YYYY-MM".
func monthTotals(q *gorm.DB) (map[string]float64, error) {
	var rows []monthTotal
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}

	out := make(map[string]float64, len(rows))
	for _, r := range rows {
		out[r.Month] = r.Total
	}
	return out, nil
}

// GetMonthlyReport godoc
// @Summary Get the monthly expense and invoice report (admin only)
// @Description Twelve months of one year: expenses (transactions by bulan_realisasi), billed invoices, received payments, PPN and fees (Kliring invoices), and received (without PPN) minus total expenses (project + operational). Operational expenses (cost_operations) are included only when no project_id filter is given. basis=kas (default) places invoices by tgl_tagihan (billed) and tgl_bayar (received). basis=periode places each invoice in every month of its periode_tagihan, so an SPR invoice counts in each month it bills. margin (penerimaan - project expenses) and selisih_operasional (margin - operational expenses), with their percentages of penerimaan, are null unless the month has a bill and penerimaan equals tagihan; their totals cover only those months.
// @Tags Reports
// @Security BearerAuth
// @Param year query int false "Year (default: current year)"
// @Param basis query string false "kas (default, by tgl_tagihan / tgl_bayar) or periode (by periode_tagihan)" Enums(kas, periode)
// @Param project_id query string false "Limit to one project (UUID)"
// @Success 200 {object} map[string]any "Rows per month, plus totals"
// @Failure 400 {object} map[string]any "Invalid year"
// @Failure 403 {object} map[string]any "Admin access required"
// @Failure 500 {object} map[string]any "Internal server error"
// @Router /api/reports/monthly [get]
func GetMonthlyReport(c *fiber.Ctx) error {
	year := time.Now().Year()
	if y := c.Query("year"); y != "" {
		parsed, err := strconv.Atoi(y)
		if err != nil || parsed < 2000 || parsed > 2100 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "year must be between 2000 and 2100"})
		}
		year = parsed
	}
	basis := reportBasisKas
	switch b := c.Query("basis"); b {
	case "", reportBasisKas:
	case reportBasisPeriode:
		basis = reportBasisPeriode
	default:
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "basis must be kas or periode"})
	}
	projectID := c.Query("project_id")
	prefix := strconv.Itoa(year) + "-%"

	scope := func(db *gorm.DB) *gorm.DB {
		if projectID != "" {
			return db.Where("project_id = ?", projectID)
		}
		return db
	}

	pengeluaran, err := monthTotals(scope(config.DB.Model(&models.Transaction{})).
		Select("bulan_realisasi AS month, COALESCE(SUM(jumlah_realisasi), 0) AS total").
		Where("bulan_realisasi LIKE ?", prefix).
		Group("bulan_realisasi"))
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to aggregate transactions"})
	}

	// Operational expenses belong to no project, so a project filter excludes them.
	operasional := map[string]float64{}
	if projectID == "" {
		operasional, err = monthTotals(config.DB.Model(&models.CostOperation{}).
			Select("bulan_realisasi AS month, COALESCE(SUM(jumlah), 0) AS total").
			Where("bulan_realisasi LIKE ?", prefix).
			Group("bulan_realisasi"))
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to aggregate cost operations"})
		}
	}

	// Billed amount: kas places it by tgl_tagihan, periode by each month of periode_tagihan.
	tagihan, err := invoiceMonthTotals(basis, projectID, "tgl_tagihan", "invoices.nilai", false, prefix)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to aggregate invoices"})
	}

	penerimaan, err := invoiceMonthTotals(basis, projectID, "tgl_bayar", "invoices.nilai_penerimaan", true, prefix)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to aggregate invoices"})
	}

	ppn, err := invoiceMonthTotals(basis, projectID, "tgl_bayar", "invoices.nilai_ppn", true, prefix)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to aggregate invoices"})
	}

	// Deductions taken at Kliring: the billed amount that was not received.
	potongan, err := invoiceMonthTotals(basis, projectID, "tgl_bayar", "invoices.nilai - invoices.nilai_penerimaan - invoices.nilai_ppn", true, prefix)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to aggregate invoices"})
	}

	fee, err := invoiceMonthTotals(basis, projectID, "tgl_bayar", "invoices.manajemen_fee", true, prefix)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to aggregate invoices"})
	}

	rows := make([]MonthlyReportRow, 0, 12)
	var totals MonthlyReportTotals
	// Sums over the months that have a margin, for the margin totals.
	var marginSum, marginOperasional, marginPenerimaan float64
	for m := 1; m <= 12; m++ {
		key := time.Date(year, time.Month(m), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
		total := pengeluaran[key] + operasional[key]
		row := MonthlyReportRow{
			Month:            key,
			Pengeluaran:      pengeluaran[key],
			Operasional:      operasional[key],
			TotalPengeluaran: total,
			Tagihan:          tagihan[key],
			Penerimaan:       penerimaan[key],
			PPN:              ppn[key],
			PenerimaanPPN:    penerimaan[key] + ppn[key],
			Potongan:         potongan[key],
			ManajemenFee:     fee[key],
			Selisih:          penerimaan[key] - total,
		}
		if margin, ok := helpers.CalculateMargin(row.Tagihan, row.Penerimaan, row.Pengeluaran); ok {
			row.MonthlyMargin = newMonthlyMargin(margin, row.Operasional, row.Penerimaan)
			marginSum += margin
			marginOperasional += row.Operasional
			marginPenerimaan += row.Penerimaan
		}
		rows = append(rows, row)

		totals.Pengeluaran += row.Pengeluaran
		totals.Operasional += row.Operasional
		totals.TotalPengeluaran += row.TotalPengeluaran
		totals.Tagihan += row.Tagihan
		totals.Penerimaan += row.Penerimaan
		totals.PPN += row.PPN
		totals.PenerimaanPPN += row.PenerimaanPPN
		totals.Potongan += row.Potongan
		totals.ManajemenFee += row.ManajemenFee
		totals.Selisih += row.Selisih
	}

	if marginPenerimaan > 0 {
		totals.MonthlyMargin = newMonthlyMargin(marginSum, marginOperasional, marginPenerimaan)
	}

	return c.JSON(fiber.Map{"year": year, "rows": rows, "totals": totals})
}

// OperationalSummaryRow is one operational cost type's total for the year.
type OperationalSummaryRow struct {
	OperationalCostTypeID uuid.UUID `json:"operational_cost_type_id"`
	NamaBiaya             string    `json:"nama_biaya"`
	Total                 float64   `json:"total"`
}

// GetOperationalSummaryReport godoc
// @Summary Get operational expense totals per cost type for a year (admin only)
// @Tags Reports
// @Security BearerAuth
// @Param year query int false "Year (default: current year)"
// @Success 200 {object} map[string]any "Totals per operational cost type"
// @Failure 400 {object} map[string]any "Invalid year"
// @Failure 403 {object} map[string]any "Admin access required"
// @Failure 500 {object} map[string]any "Internal server error"
// @Router /api/reports/operational-summary [get]
func GetOperationalSummaryReport(c *fiber.Ctx) error {
	year := time.Now().Year()
	if y := c.Query("year"); y != "" {
		parsed, err := strconv.Atoi(y)
		if err != nil || parsed < 2000 || parsed > 2100 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "year must be between 2000 and 2100"})
		}
		year = parsed
	}

	rows := []OperationalSummaryRow{}
	err := config.DB.Table("cost_operations AS co").
		Select("co.operational_cost_type_id, t.nama_biaya, COALESCE(SUM(co.jumlah), 0) AS total").
		Joins("JOIN operational_cost_types t ON t.id = co.operational_cost_type_id").
		Where("co.bulan_realisasi LIKE ?", strconv.Itoa(year)+"-%").
		Group("co.operational_cost_type_id, t.nama_biaya").
		Order("total DESC").
		Scan(&rows).Error
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to aggregate cost operations"})
	}

	var total float64
	for _, r := range rows {
		total += r.Total
	}
	return c.JSON(fiber.Map{"year": year, "rows": rows, "total": total})
}
