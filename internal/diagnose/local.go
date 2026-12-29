package diagnose

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// LogDir is where an app running locally writes its logs, a file each time
// it starts, named after when (MarkRosemaker/logutil).
const LogDir = "logs"

// Local reads the log files of the app in dir written since since, and the
// newest whenever it was, and asks the app at port whether it answers.
func Local(ctx context.Context, dir string, port int, since time.Time, client *http.Client) (Report, error) {
	paths, err := filepath.Glob(filepath.Join(dir, LogDir, "*.log"))
	if err != nil {
		return Report{}, err
	}

	if len(paths) == 0 {
		return Report{}, fmt.Errorf("no log files in %s: the app writes them where it is started, as make run does", filepath.Join(dir, LogDir))
	}

	slices.Sort(paths)

	var recent []string

	for i, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return Report{}, err
		}

		if i == len(paths)-1 || !info.ModTime().Before(since) {
			recent = append(recent, p)
		}
	}

	r, err := Files(recent, since)
	if err != nil {
		return Report{}, err
	}

	if port != 0 {
		r.Status = append([]string{answers(ctx, client, port)}, r.Status...)
	}

	return r, nil
}

// answers says whether the app answers its health check on this machine.
func answers(ctx context.Context, client *http.Client, port int) string {
	url := fmt.Sprintf("http://127.0.0.1:%d/health", port)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Sprintf("its health check could not be asked: %v", err)
	}

	res, err := client.Do(req)
	if err != nil {
		return fmt.Sprintf("it does not answer at %s: %v", url, err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return fmt.Sprintf("it answers at %s, but with %s", url, res.Status)
	}

	return "it answers at " + url
}

// Files reads the given log files, in order, keeping what was written since
// since; a line that says not when is kept.
func Files(paths []string, since time.Time) (Report, error) {
	r := Report{Source: strings.Join(paths, ", ")}

	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			return Report{}, err
		}

		entries, err := Read(f)
		_ = f.Close()

		if err != nil {
			return Report{}, fmt.Errorf("reading %s: %w", p, err)
		}

		for _, e := range entries {
			if e.Time.IsZero() || !e.Time.Before(since) {
				r.Entries = append(r.Entries, e)
			}
		}
	}

	return r, nil
}
