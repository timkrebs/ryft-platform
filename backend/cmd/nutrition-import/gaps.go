package main

import (
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/timkrebs/ryft/internal/store"
)

// printGaps writes the gap list (D474) as a table, most accounts first: the GTIN, the bucket of its estimated
// distinct accounts over the three-month window. Nothing below k reaches it, and nothing per month.
func printGaps(out io.Writer, gaps []store.CatalogGapRow) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "gtin\taccounts")
	for _, g := range gaps {
		fmt.Fprintf(w, "%s\t%s\n", g.GTIN, g.Accounts)
	}
	return w.Flush()
}
