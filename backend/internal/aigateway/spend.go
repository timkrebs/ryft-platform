package aigateway

// SpendRatio reports monthly spend as a fraction of the configured ceiling and
// whether it has reached 80 percent. Both amounts are in micro-USD.
func SpendRatio(spend uint64, ceiling int64) (ratio float64, high bool) {
	if ceiling <= 0 {
		return 0, false
	}
	// The smallest whole micro-dollar amount at or above four fifths.
	threshold := uint64(ceiling - ceiling/5)
	return float64(spend) / float64(ceiling), spend >= threshold
}
