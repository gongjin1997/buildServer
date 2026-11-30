package migration

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestSortSQLFilesUsesRelativePaths(t *testing.T) {
	// Even when the parent directory contains "/dml/", relative "ddl/" scripts must sort before "dml/" and other scripts.
	dir := filepath.Join("/tmp", "dml", "release-1")
	files := []string{
		filepath.Join(dir, "other", "01.sql"),
		filepath.Join(dir, "dml", "01.sql"),
		filepath.Join(dir, "ddl", "02.sql"),
		filepath.Join(dir, "ddl", "01.sql"),
	}
	sortSQLFiles(dir, files)
	want := []string{
		filepath.Join(dir, "ddl", "01.sql"),
		filepath.Join(dir, "ddl", "02.sql"),
		filepath.Join(dir, "dml", "01.sql"),
		filepath.Join(dir, "other", "01.sql"),
	}
	if !reflect.DeepEqual(files, want) {
		t.Fatalf("sortSQLFiles = %v, want %v", files, want)
	}
}

func TestSortSQLFilesKeepsGroupsTogether(t *testing.T) {
	dir := "/sql"
	files := []string{
		"/sql/20260102_001_b/ddl/001_b.sql",
		"/sql/20260101_001_a/dml/001_a.sql",
		"/sql/20260102_001_b/dml/001_b.sql",
		"/sql/20260101_001_a/ddl/001_a.sql",
	}
	sortSQLFiles(dir, files)
	want := []string{
		"/sql/20260101_001_a/ddl/001_a.sql",
		"/sql/20260101_001_a/dml/001_a.sql",
		"/sql/20260102_001_b/ddl/001_b.sql",
		"/sql/20260102_001_b/dml/001_b.sql",
	}
	if !reflect.DeepEqual(files, want) {
		t.Fatalf("sortSQLFiles = %v, want %v", files, want)
	}
}
