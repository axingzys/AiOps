package capability

import (
	"net/url"
	"reflect"
	"testing"
)

func TestParseListQueryCanonicalizesRepeatedFilters(t *testing.T) {
	values := url.Values{
		"health": {"Unknown", "Healthy", "Unknown", ""},
		"page":   {"2"}, "pageSize": {"50"}, "configured": {"false"},
	}
	got, err := ParseListQuery(values, CapabilityQuerySpec)
	if err != nil {
		t.Fatalf("ParseListQuery: %v", err)
	}
	if got.Page != 2 || got.PageSize != 50 {
		t.Fatalf("unexpected paging: %#v", got)
	}
	if want := []string{"Healthy", "Unknown"}; !reflect.DeepEqual(got.Filters["health"], want) {
		t.Fatalf("health = %#v, want %#v", got.Filters["health"], want)
	}
}

func TestParseListQueryRejectsUnknownEnum(t *testing.T) {
	_, err := ParseListQuery(url.Values{"health": {"green"}}, CapabilityQuerySpec)
	if queryErr, ok := err.(*QueryError); !ok || queryErr.Field != "health" {
		t.Fatalf("expected health QueryError, got %T %v", err, err)
	}
}

func TestParseListQueryRejectsBadBooleanAndSort(t *testing.T) {
	if _, err := ParseListQuery(url.Values{"configured": {"1"}}, CapabilityQuerySpec); err == nil {
		t.Fatal("expected invalid boolean to fail")
	}
	if _, err := ParseListQuery(url.Values{"sort": {"updatedAt:desc"}}, CapabilityQuerySpec); err == nil {
		t.Fatal("expected non-whitelisted sort to fail")
	}
}

func TestParseListQueryRejectsUnknownField(t *testing.T) {
	_, err := ParseListQuery(url.Values{"futureFilter": {"value"}}, CapabilityQuerySpec)
	if queryErr, ok := err.(*QueryError); !ok || queryErr.Field != "futureFilter" {
		t.Fatalf("expected futureFilter QueryError, got %T %v", err, err)
	}
}

func TestParseListQueryUsesStableDefaultSort(t *testing.T) {
	got, err := ParseListQuery(url.Values{}, OperationQuerySpec)
	if err != nil {
		t.Fatalf("ParseListQuery: %v", err)
	}
	want := []SortField{{Field: "createdAt", Direction: "desc"}, {Field: "id", Direction: "desc"}}
	if !reflect.DeepEqual(got.Sort, want) {
		t.Fatalf("sort = %#v, want %#v", got.Sort, want)
	}
}
