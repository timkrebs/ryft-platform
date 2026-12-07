// Package testdb gives a Postgres-backed test a fresh, fully migrated database of its own,
// copied from a template database that holds every migration.
//
// Why (D382): every test migrated a database of its own, and with a hundred migrations
// that pushed cmd/api and internal/store past go test's 10-minute timeout in CI.
//
// The template is built once per migration set (db.MigrationsKey in its name) and shared by
// every package's tests on the server; a test's database is CREATE DATABASE ... TEMPLATE, a
// copy, instead of running every migration again. The copy is the database the migrations
// would have produced (schema, rows and grants; the service roles are cluster-wide), so a
// test sees what it saw when it migrated its own. A local server keeps one template per
// migration set (ryft_tmpl_<key>); dropping them is safe, the next run builds the current one.
//
// Tests only (depguard: internal/testsupport/...); internal/db's own migration tests keep
// migrating step by step. It imports internal/db, so internal/db's tests cannot use it
// (testsupport itself stays a leaf for them).
package testdb
