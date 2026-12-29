package helpers_test

import (
	"testing"

	"gatra-budget-backend/helpers"

	"github.com/stretchr/testify/assert"
)

func TestInclusivePPN(t *testing.T) {
	assert.Equal(t, 990_000.0, helpers.InclusivePPN(9_990_000))
	assert.Equal(t, 981_081.0, helpers.InclusivePPN(9_900_000), "rounded to whole rupiah")
	assert.Equal(t, 0.0, helpers.InclusivePPN(10_000_000), "the client collects PPN from 10jt up")
	assert.Equal(t, 0.0, helpers.InclusivePPN(0))
}
