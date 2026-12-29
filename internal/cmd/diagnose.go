package cmd

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/MarkRosemaker/devtool/internal/diagnose"
	"github.com/MarkRosemaker/devtool/internal/hosting"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/go-api-libs/render/pkg/render"
	"github.com/spf13/afero"
	"github.com/spf13/cobra"
)

// clipboard puts a local app's summary on the clipboard; a test stands in for it.
var clipboard = copyToClipboard

// runDiagnoseCmd sums up how the web app here is doing: devtool diagnose.
func runDiagnoseCmd(cmd *cobra.Command, _ []string) error {
	f := cmd.Flags()
	sinceFlag, _ := f.GetString("since")
	logs, _ := f.GetStringArray("log")
	lines, _ := f.GetInt("lines")

	back, err := parseSince(sinceFlag)
	if err != nil {
		return err
	}

	now := time.Now()
	since := now.Add(-back)
	ctx := cmd.Context()

	if len(logs) > 0 {
		r, err := diagnose.Files(logs, since)
		if err != nil {
			return err
		}

		return r.Write(cmd.OutOrStdout(), lines)
	}

	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	def, _, err := maintain.LoadDefinition(afero.NewBasePathFs(afero.NewOsFs(), cwd))
	if err != nil {
		return err
	}

	if def.Render != nil {
		if os.Getenv(hosting.RenderKeyEnv) == "" {
			return fmt.Errorf("%s is not set: it reads the service %s from Render", hosting.RenderKeyEnv, def.Render.Service)
		}

		c, err := render.NewClient()
		if err != nil {
			return err
		}

		r, err := diagnose.Render(ctx, c, def.Render.Service, since, now)
		if err != nil {
			return err
		}

		return r.Write(cmd.OutOrStdout(), lines)
	}

	if def.Kind != maintain.KindWebapp {
		return errors.New("devtool.json says this is no web app, and names no service on Render: give --log for a log file")
	}

	port := 0
	if def.Webapp != nil {
		port = def.Webapp.Port
	}

	r, err := diagnose.Local(ctx, cwd, port, since, &http.Client{Timeout: 2 * time.Second})
	if err != nil {
		return err
	}

	var b strings.Builder
	if err := r.Write(&b, lines); err != nil {
		return err
	}

	out := cmd.OutOrStdout()
	if tool := clipboard(ctx, b.String()); tool != "" {
		//nolint:errcheck
		fmt.Fprintf(out, "On the clipboard (%s), to paste where it is needed:\n\n", tool)
	}

	_, err = fmt.Fprint(out, b.String())

	return err
}

// parseSince reads a duration as Go does, and in days, such as 7d.
func parseSince(s string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("--since %q: want a duration such as 2h or 7d", s)
		}

		return time.Duration(n) * 24 * time.Hour, nil
	}

	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("--since %q: want a duration such as 2h or 7d", s)
	}

	return d, nil
}
