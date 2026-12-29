package main

import (
	"errors"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/timkrebs/ryft/internal/store"
)

// gapsHere refuses the gap list on Cloud Run (a job sets CLOUD_RUN_JOB, a service K_SERVICE): the list prints raw
// GTINs to stdout, which there is Cloud Logging, kept and readable beyond the operator. It is a workstation-only read.
func gapsHere(getenv func(string) string) error {
	if getenv("CLOUD_RUN_JOB") != "" || getenv("K_SERVICE") != "" {
		return errors.New("-gaps runs on a workstation only, never on Cloud Run: its output would reach the logs")
	}
	return nil
}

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
