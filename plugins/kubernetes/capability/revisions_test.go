package capability

import (
	"errors"
	"net/url"
	"testing"
)

func TestRevisionQuerySpecAllowsOnlyPagingAndStableSort(t *testing.T) {
	query, err := ParseListQuery(url.Values{
		"page":     {"2"},
		"pageSize": {"5"},
		"sort":     {"revisionNumber:asc,id:asc"},
	}, RevisionQuerySpec)
	if err != nil {
		t.Fatalf("ParseListQuery: %v", err)
	}
	if query.Page != 2 || query.PageSize != 5 || len(query.Sort) != 2 {
		t.Fatalf("unexpected query: %#v", query)
	}

	_, err = ParseListQuery(url.Values{"state": {"Future"}}, RevisionQuerySpec)
	var queryErr *QueryError
	if !errors.As(err, &queryErr) || queryErr.Field != "state" {
		t.Fatalf("unknown revision filter error = %T %v", err, err)
	}
}
