package db

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
)

// MigrationsKey is a digest of what Migrate applies: the embedded migration files, by
// name and content (Migrate runs nothing else). The tests' template databases
// (internal/testsupport/testdb) carry it in their name, so an added or changed migration
// builds a new template and never reuses a stale one.
func MigrationsKey() string {
	h := sha256.New()
	// WalkDir visits in lexical order, so the digest does not depend on the machine.
	err := fs.WalkDir(migrations, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(migrations, p)
		if err != nil {
			return err
		}
		h.Write([]byte(p))
		h.Write([]byte{0})
		h.Write(b)
		h.Write([]byte{0})
		return nil
	})
	if err != nil { // embedded files: cannot fail at run time
		panic(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}
