package main

import (
	"os"
	"testing"
)

func TestMainRunsVersion(t *testing.T) {
	oldArgs := os.Args
	oldStdout := os.Stdout
	f, err := os.CreateTemp(t.TempDir(), "gofig-stdout")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	os.Stdout = f
	os.Args = []string{"gofig", "version"}
	defer func() {
		os.Args = oldArgs
		os.Stdout = oldStdout
	}()
	main()
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
