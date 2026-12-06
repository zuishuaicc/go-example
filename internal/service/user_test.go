package service

import "testing"

// TestNormalizePagination 验证分页参数归一化规则。
func TestNormalizePagination(t *testing.T) {
	tests := []struct {
		page, size         int
		wantPage, wantSize int
	}{
		{0, 0, 1, 20},
		{-1, -5, 1, 20},
		{1, 10, 1, 10},
		{3, 100, 3, 100},
		{2, 101, 2, 100},
		{2, 1000, 2, 100},
	}

	for _, tt := range tests {
		gotPage, gotSize := NormalizePagination(tt.page, tt.size)
		if gotPage != tt.wantPage || gotSize != tt.wantSize {
			t.Errorf("NormalizePagination(%d, %d) = (%d, %d), want (%d, %d)",
				tt.page, tt.size, gotPage, gotSize, tt.wantPage, tt.wantSize)
		}
	}
}
