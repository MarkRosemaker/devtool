package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"text/tabwriter"

	"github.com/MarkRosemaker/devtool/internal/publish"
	"github.com/MarkRosemaker/devtool/internal/run"
	"github.com/spf13/cobra"
)

// runPublishCmd makes an API library public and prints its showcase post:
// devtool publish OWNER/NAME.
func runPublishCmd(cmd *cobra.Command, positional []string) error {
	if len(positional) != 1 {
		return fmt.Errorf("%s publish takes one OWNER/NAME, got %q", name, positional)
	}

	owner, repoName, ok := strings.Cut(positional[0], "/")
	if !ok {
		return fmt.Errorf(`invalid repository %q, want "owner/name"`, positional[0])
	}

	token := os.Getenv(run.TokenEnv)
	if token == "" {
		return fmt.Errorf("%s is not set: publish changes the repository on GitHub", run.TokenEnv)
	}

	res, err := publish.Publish(cmd.Context(), publish.NewGitHub(token), owner, repoName)
	if err != nil {
		return err
	}

	return report(cmd.Context(), cmd.OutOrStdout(), owner+"/"+repoName, res, copyToClipboard)
}

// report says what publish did: the repository's link, the two showcase
// links and the post, which copy puts on the clipboard where it can.
func report(ctx context.Context, w io.Writer, repo string, res publish.Result, copy func(context.Context, string) string) error {
	done := "is public now"
	if res.WasPublic {
		done = "was public already"
	}

	//nolint:errcheck
	fmt.Fprintf(w, "%s %s: %s\n\nThe showcase projects to submit with the post:\n\n", repo, done, res.Repo)

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	//nolint:errcheck
	fmt.Fprintf(tw, "Title\tLink\nGo API Library\t%s\nOpenAPI\t%s\n", res.Repo, res.Spec)

	if err := tw.Flush(); err != nil {
		return err
	}

	where := "Copy it from here:"
	if tool := copy(ctx, res.Post); tool != "" {
		where = "It is on the clipboard (" + tool + "), and here:"
	}

	_, err := fmt.Fprintf(w, "\nThe post. %s\n\n%s", where, res.Post)

	return err
}

// clipboards are the commands that put their input on the clipboard, by
// system, in the order tried.
var clipboards = [][]string{
	{"pbcopy"},
	{"wl-copy"},
	{"xclip", "-selection", "clipboard"},
	{"xsel", "--clipboard", "--input"},
	{"clip.exe"},
}

// copyToClipboard puts text on the clipboard with the first of clipboards
// this machine has, and names it, or "" where there is none or it failed: a
// server has no clipboard, and the post is printed all the same.
func copyToClipboard(ctx context.Context, text string) string {
	for _, c := range clipboards {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}

		cmd := exec.CommandContext(ctx, c[0], c[1:]...)
		cmd.Stdin = strings.NewReader(text)

		if cmd.Run() == nil {
			return c[0]
		}
	}

	return ""
}
