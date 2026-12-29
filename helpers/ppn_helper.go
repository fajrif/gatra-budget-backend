package helpers

import "math"

const (
	// PPNThreshold: a bill below this amount is paid with PPN included, and
	// Gatra remits the PPN. From this amount up the client collects it.
	PPNThreshold = 10_000_000
	// PPNRate is the PPN percentage.
	PPNRate = 11
)

// InclusivePPN returns the PPN contained in a bill that already includes it
// (nilai x 11/111), rounded to whole rupiah. It is 0 from PPNThreshold up.
func InclusivePPN(nilai float64) float64 {
	if nilai <= 0 || nilai >= PPNThreshold {
		return 0
	}
	return math.Round(nilai * PPNRate / (100 + PPNRate))
}
