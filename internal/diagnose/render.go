package diagnose

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/go-api-libs/render/pkg/render"
)

// maxRenderLines is how many lines are read from Render at most, the latest.
const maxRenderLines = 2000

// Render reads how the service stands on Render: its last deploys, what Render
// saw of it, and its logs since since, until now.
func Render(ctx context.Context, c *render.Client, service string, since, now time.Time) (Report, error) {
	svc, err := c.RetrieveService(ctx, service)
	if err != nil {
		return Report{}, fmt.Errorf("reading the service on Render: %w", err)
	}

	r := Report{Source: fmt.Sprintf("%s on Render (%s)", svc.Name, svc.DashboardURL)}

	if svc.Suspended == render.SuspendedItemSuspended {
		r.Status = append(r.Status, "it is suspended")
	}

	deploys, err := c.ListDeploys(ctx, service, &render.ListDeploysParams{Limit: 3})
	if err != nil {
		return Report{}, fmt.Errorf("reading the service's deploys: %w", err)
	}

	for _, d := range deploys {
		r.Status = append(r.Status, deployLine(d.Deploy))
	}

	events, err := c.ListEvents(ctx, service, &render.ListEventsParams{StartTime: since, EndTime: now, Limit: 20})
	if err != nil {
		return Report{}, fmt.Errorf("reading what Render saw of the service: %w", err)
	}

	for _, e := range events {
		r.Status = append(r.Status, fmt.Sprintf("Render saw %s at %s", e.Event.Type, e.Event.Timestamp.UTC().Format(time.DateTime)))
	}

	if r.Entries, err = renderLogs(ctx, c, svc.OwnerID, service, since, now); err != nil {
		return Report{}, err
	}

	return r, nil
}

// deployLine says how a deploy went, and of what.
func deployLine(d render.Deploy) string {
	line := fmt.Sprintf("deploy %s: %s", d.ID, d.Status)

	if !d.FinishedAt.IsZero() {
		line += ", finished " + d.FinishedAt.UTC().Format(time.DateTime)
	} else if !d.StartedAt.IsZero() {
		line += ", started " + d.StartedAt.UTC().Format(time.DateTime)
	}

	if d.Commit.ID != "" {
		subject, _, _ := strings.Cut(d.Commit.Message, "\n")
		line += fmt.Sprintf(", of %.7s %q", d.Commit.ID, subject)
	}

	return line
}

// renderLogs reads the service's logs, newest first as Render pages them, and
// returns them oldest first.
func renderLogs(ctx context.Context, c *render.Client, owner, service string, since, now time.Time) ([]Entry, error) {
	var entries []Entry

	params := render.ListLogsParams{
		OwnerID: owner, Resource: []string{service},
		StartTime: since, EndTime: now, Direction: render.DirectionBackward, Limit: 100,
	}

	for len(entries) < maxRenderLines {
		page, err := c.ListLogs(ctx, params)
		if err != nil {
			return nil, fmt.Errorf("reading the service's logs: %w", err)
		}

		for _, l := range page.Logs {
			labels := make(map[render.Logs200LogLabelName]string, len(l.Labels))
			for _, label := range l.Labels {
				labels[label.Name] = label.Value
			}

			kind := labels[render.Logs200LogLabelNameType]
			e := Parse(l.Message, l.Timestamp, labels[render.Logs200LogLabelNameLevel])
			e.Line = strings.TrimSpace(fmt.Sprintf("%s %s %s", l.Timestamp.UTC().Format(time.DateTime), kind, l.Message))
			entries = append(entries, e)
		}

		if !page.HasMore || len(page.Logs) == 0 {
			break
		}

		params.StartTime, params.EndTime = page.NextStartTime, page.NextEndTime
	}

	// Render gives the newest page first, each oldest first.
	slices.SortStableFunc(entries, func(a, b Entry) int { return a.Time.Compare(b.Time) })

	return entries, nil
}
