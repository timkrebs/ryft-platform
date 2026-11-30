package store

// ageStoreError keeps database values out of the service logs and error bodies (D336).
type ageStoreError struct{ cause error }

func (ageStoreError) Error() string   { return "RYFT Age store operation failed" }
func (e ageStoreError) Unwrap() error { return e.cause }
