package cmd

import (
	"errors"
	"fmt"

	"github.com/MarkRosemaker/devtool-engine/selfupdate"
	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/internal/run"
	"github.com/spf13/cobra"
)

// runReleaseCmd builds a repository of the list and publishes it as a GitHub
// release: devtool release NAME --config LIST.
func runReleaseCmd(cmd *cobra.Command, positional []string) error {
	f := cmd.Flags()

	cfgPath, _ := f.GetString("config")
	asJSON, _ := f.GetBool("json")

	// Settled first, so a command line refused below is reported the way the
	// caller asked to read it.
	events := emitter(asJSON)

	if len(positional) != 1 {
		return fmt.Errorf("%s release takes one repository, got %q", name, positional)
	}

	if cfgPath == "" {
		return errors.New("release needs --config, the list the repository is looked up in")
	}

	cfg, err := run.OpenConfigFile(cmd.Context(), cfgPath, config.StateName)
	if err != nil {
		return err
	}

	svc, err := run.New(cmd.Context(), cfg, events, false, selfupdate.Version())
	if err != nil {
		return err
	}

	return reported(asJSON, svc.Release(cmd.Context(), positional[0]))
}
