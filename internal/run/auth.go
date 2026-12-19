package run

import (
	"cmp"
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

// hugoOsEnvVar sets the variables Hugo passes to what it runs, go and so git
// among them, as a pattern that replaces Hugo's default, [hugoOsEnv].
const hugoOsEnvVar = "HUGO_SECURITY_EXEC_OSENV"

// hugoOsEnv is Hugo's default security.exec.osEnv, as of v0.172.0.
const hugoOsEnv = `(?i)^((HTTPS?|NO)_PROXY|PATH(EXT)?|APPDATA|TE?MP|TERM|GO\w+|` +
	`(XDG_CONFIG_)?HOME|USERPROFILE|SSH_AUTH_SOCK|DISPLAY|LANG|SYSTEMDRIVE|PROGRAMDATA)$`

// gitHubHelper answers git's request for GitHub credentials with the run's
// token, read from the environment when git asks, so no config value holds it.
const gitHubHelper = `!f() { test "$1" = get && echo username=x-access-token && ` +
	`echo "password=$` + TokenEnv + `"; }; f`

// authenticate lets every process the run starts fetch the owners' private
// modules with the run's token: go stops asking the public proxy and checksum
// database about them, and git, which go fetches them with, answers GitHub with
// the token rather than with whatever credentials the machine has, also where
// Hugo runs go.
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

	// Only what the machine sets: the rest follow GOPRIVATE, which Hugo sets to *.* for go.
	out, err := exec.CommandContext(ctx, "go", append([]string{"env", "-changed", "-json"}, private...)...).Output()
	if err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}

	var set map[string]string
	if err := json.Unmarshal(out, &set); err != nil {
		return nil, fmt.Errorf("reading go env: %w", err)
	}

	patterns := make([]string, 0, len(owners))
	for _, owner := range owners {
		patterns = append(patterns, "github.com/"+owner)
	}

	env := make(map[string]string, len(private)+6)
	for _, name := range private {
		if v, ok := set[name]; ok || name == "GOPRIVATE" {
			env[name] = addPatterns(v, patterns)
		}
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

	// Hugo passes on only the variables this accepts: the machine's or Hugo's own, and the run's.
	env[hugoOsEnvVar] = cmp.Or(os.Getenv(hugoOsEnvVar), hugoOsEnv) +
		`|^(GIT_CONFIG_(COUNT|KEY_\d+|VALUE_\d+)|` + TokenEnv + `)$`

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
