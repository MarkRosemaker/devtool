package run

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/MarkRosemaker/devtool/internal/config"
)

// gitHubHelper answers git's request for GitHub credentials with the run's
// token, read from the environment when git asks, so no config value holds it.
const gitHubHelper = `!f() { test "$1" = get && echo username=x-access-token && ` +
	`echo "password=$` + TokenEnv + `"; }; f`

// authenticate lets every process the run starts fetch the owners' private
// modules with the run's token: go stops asking the public proxy and checksum
// database about them, and git, which go fetches them with, answers GitHub with
// the token rather than with whatever credentials the machine has.
func authenticate(ctx context.Context, owners []string) error {
	env, err := authEnv(ctx, owners)
	if err != nil {
		return err
	}

	for k, v := range env {
		if err := os.Setenv(k, v); err != nil {
			return fmt.Errorf("setting %s: %w", k, err)
		}
	}

	return nil
}

// authEnv is the environment [authenticate] sets, given the one the process
// has.
func authEnv(ctx context.Context, owners []string) (map[string]string, error) {
	private := []string{"GOPRIVATE", "GONOPROXY", "GONOSUMDB"}

	out, err := exec.CommandContext(ctx, "go", append([]string{"env", "-json"}, private...)...).Output()
	if err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}

	var current map[string]string
	if err := json.Unmarshal(out, &current); err != nil {
		return nil, fmt.Errorf("reading go env: %w", err)
	}

	patterns := make([]string, 0, len(owners))
	for _, owner := range owners {
		patterns = append(patterns, "github.com/"+owner)
	}

	env := make(map[string]string, len(private)+5)
	for _, name := range private {
		env[name] = addPatterns(current[name], patterns)
	}

	// Entries the machine passes in this way stay; the run's follow them.
	n := 0
	if s := os.Getenv("GIT_CONFIG_COUNT"); s != "" {
		if n, err = strconv.Atoi(s); err != nil {
			return nil, fmt.Errorf("GIT_CONFIG_COUNT %q: %w", s, err)
		}
	}

	// An empty helper first clears the machine's own, which git would ask first.
	for i, v := range []string{"", gitHubHelper} {
		env[fmt.Sprintf("GIT_CONFIG_KEY_%d", n+i)] = "credential.https://github.com.helper"
		env[fmt.Sprintf("GIT_CONFIG_VALUE_%d", n+i)] = v
	}

	env["GIT_CONFIG_COUNT"] = strconv.Itoa(n + 2)

	return env, nil
}

// addPatterns adds patterns missing from a comma-separated list of module path
// patterns.
func addPatterns(list string, patterns []string) string {
	var all []string

	for p := range strings.SplitSeq(list, ",") {
		if p = strings.TrimSpace(p); p != "" && !slices.Contains(all, p) {
			all = append(all, p)
		}
	}

	for _, p := range patterns {
		if !slices.Contains(all, p) {
			all = append(all, p)
		}
	}

	return strings.Join(all, ",")
}

// owners lists the configuration's owners, and any more given.
func owners(cfg config.Config, more ...string) []string {
	names := make([]string, 0, len(cfg)+len(more))
	for name := range cfg.ByIndex() {
		names = append(names, name)
	}

	return append(names, more...)
}
