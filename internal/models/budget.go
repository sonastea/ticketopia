package models

import (
	"math/big"
	"regexp"
)

var usdDecimal = regexp.MustCompile(`^[0-9]{1,18}([.][0-9]{1,12})?$`)

// MinimumUSD returns the lowest comparable advertised USD minimum, preserving its display precision.
func MinimumUSD(ranges []PriceRange) *string {
	var min *big.Rat
	var amount *string
	for _, r := range ranges {
		if r.Currency != "USD" || r.Min == nil || !usdDecimal.MatchString(*r.Min) {
			continue
		}
		n, _ := new(big.Rat).SetString(*r.Min)
		if min == nil || n.Cmp(min) < 0 {
			min, amount = n, r.Min
		}
	}
	return amount
}
