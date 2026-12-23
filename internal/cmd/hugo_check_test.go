package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestHugoChecksTakeNoArguments: hugo lint and hugo vet refuse an argument, naming it.
func TestHugoChecksTakeNoArguments(t *testing.T) {
	for use, run := range map[string]func(*cobra.Command, []string) error{"lint": runHugoLintCmd, "vet": runHugoVetCmd} {
		err := run(&cobra.Command{}, []string{"layouts"})
		if want := "hugo " + use + ` takes no arguments, got "layouts"`; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("hugo %s = %v, want an error holding %q", use, err, want)
		}
	}
}
