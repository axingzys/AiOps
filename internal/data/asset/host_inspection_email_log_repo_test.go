package asset

import "testing"

func TestNormalizeHostInspectionEmailLogPagination(t *testing.T) {
	tests := []struct {
		name         string
		page         int
		pageSize     int
		wantPage     int
		wantPageSize int
	}{
		{name: "defaults invalid page", page: 0, pageSize: 5, wantPage: 1, wantPageSize: 5},
		{name: "defaults invalid page size", page: 2, pageSize: 0, wantPage: 2, wantPageSize: 10},
		{name: "caps page size over ten", page: 3, pageSize: 11, wantPage: 3, wantPageSize: 10},
		{name: "keeps valid values", page: 4, pageSize: 7, wantPage: 4, wantPageSize: 7},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotPage, gotPageSize := normalizeEmailLogPagination(tt.page, tt.pageSize)
			if gotPage != tt.wantPage || gotPageSize != tt.wantPageSize {
				t.Fatalf("normalizeEmailLogPagination(%d, %d) = (%d, %d), want (%d, %d)", tt.page, tt.pageSize, gotPage, gotPageSize, tt.wantPage, tt.wantPageSize)
			}
		})
	}
}
