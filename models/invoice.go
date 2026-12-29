package models

import (
	"time"

	"github.com/google/uuid"
)

// Invoice statuses. Kliring means the invoice has been paid.
const (
	InvoiceStatusSubmit  = "Submit"
	InvoiceStatusKliring = "Kliring"
)

// Payment methods. Kontrak is paid per contract (one billing month per
// invoice); SPR is the client's cash advance (one or more billing months).
const (
	PaymentMethodKontrak = "Kontrak"
	PaymentMethodSPR     = "SPR"
)

type Invoice struct {
	ID          uuid.UUID `gorm:"type:uuid;primary_key;default:uuid_generate_v4()" json:"id"`
	NoInvoice   string    `gorm:"not null;uniqueIndex" json:"no_invoice"`
	ProjectID   uuid.UUID `gorm:"type:uuid;not null" json:"project_id"`
	Project     *Project  `gorm:"foreignKey:ProjectID" json:"project,omitempty"`
	NamaInvoice string    `gorm:"not null" json:"nama_invoice"`
	TglTagihan  Date      `gorm:"not null" json:"tgl_tagihan"`
	TglBayar    *Date     `json:"tgl_bayar,omitempty"`
	Status      string    `gorm:"not null;default:'Submit'" json:"status"`
	// MetodePembayaran and PeriodeTagihan say which month(s) of the project the
	// invoice bills for, which can differ from tgl_tagihan / tgl_bayar.
	MetodePembayaran string    `gorm:"not null;default:'Kontrak'" json:"metode_pembayaran"`
	PeriodeTagihan   MonthList `gorm:"type:varchar(7)[];not null" json:"periode_tagihan"`
	// Nilai is the billed amount (Nilai Tagihan). NilaiPenerimaan is the amount
	// actually received without PPN, set when the invoice is cleared (Kliring).
	// NilaiPPN is the PPN included in the payment of a bill below Rp 10.000.000
	// (see helpers.InclusivePPN). Deductions explain the rest:
	// nilai = nilai_penerimaan + nilai_ppn + SUM(deductions).
	Nilai           float64            `gorm:"type:numeric(20,2);not null" json:"nilai"`
	NilaiPenerimaan *float64           `gorm:"type:numeric(20,2)" json:"nilai_penerimaan"`
	NilaiPPN        float64            `gorm:"column:nilai_ppn;type:numeric(20,2);not null;default:0" json:"nilai_ppn"`
	Deductions      []InvoiceDeduction `gorm:"foreignKey:InvoiceID" json:"deductions,omitempty"`
	Description     *string            `json:"description,omitempty"`
	ManajemenFee    float64            `gorm:"type:numeric(20,2);not null;default:0" json:"manajemen_fee"`
	CreatedBy       string             `json:"created_by"`
	CreatedAt       time.Time          `json:"created_at"`
	UpdatedAt       time.Time          `json:"updated_at"`
}

func (Invoice) TableName() string {
	return "invoices"
}

// InvoiceRequest is the client-bindable subset of Invoice. It excludes
// CreatedBy, which is set from the authenticated user, and the clearing fields
// (status, tgl_bayar, nilai_penerimaan, nilai_ppn, deductions), which only the Kliring
// endpoints change. A new invoice always starts as Submit.
type InvoiceRequest struct {
	NoInvoice        string   `json:"no_invoice"`
	ProjectID        string   `json:"project_id"`
	NamaInvoice      string   `json:"nama_invoice"`
	TglTagihan       string   `json:"tgl_tagihan"`
	MetodePembayaran string   `json:"metode_pembayaran"`
	PeriodeTagihan   []string `json:"periode_tagihan"`
	Nilai            float64  `json:"nilai"`
	Description      *string  `json:"description"`
	ManajemenFee     *float64 `json:"manajemen_fee"`
}
