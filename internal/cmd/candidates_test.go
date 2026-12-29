package cmd

import (
	"context"
	"testing"

	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis"
	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis/freepublicapistest"
)

// catalogFake lists apis as freepublicapis.com does: 100 of them where it is asked for no number.
type catalogFake struct {
	freepublicapis.UnimplementedService

	apis freepublicapis.ListedAPIs
	sort freepublicapis.Sort
}

func (f *catalogFake) ListAPIs(_ context.Context, p *freepublicapis.ListAPIsParams) (freepublicapis.ListedAPIs, error) {
	f.sort = p.Sort

	limit := 100
	if p.Limit != nil {
		limit = *p.Limit
	}

	return f.apis[:min(limit, len(f.apis))], nil
}

func TestCatalogListsPastTheFirstHundred(t *testing.T) {
	t.Parallel()

	f := &catalogFake{apis: make(freepublicapis.ListedAPIs, 250)}

	apis, err := catalog(t.Context(), freepublicapistest.NewClient(t, f))
	if err != nil {
		t.Fatal(err)
	}

	if len(apis) != 250 {
		t.Fatalf("got %d APIs, want all 250", len(apis))
	}

	if f.sort != freepublicapis.SortBest {
		t.Fatalf("sort = %q, want the healthiest first", f.sort)
	}
}
