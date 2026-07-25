package money

import (
	"errors"
	"math"
	"reflect"
	"testing"
)

func minors(as []Amount) []int64 {
	out := make([]int64, len(as))
	for i, a := range as {
		out[i] = a.Minor()
	}
	return out
}

func TestSplit(t *testing.T) {
	tests := []struct {
		total int64
		n     int
		want  []int64
	}{
		{100, 3, []int64{34, 33, 33}},
		{101, 3, []int64{34, 34, 33}},
		{-100, 3, []int64{-34, -33, -33}},
		{2, 5, []int64{1, 1, 0, 0, 0}},
		{0, 2, []int64{0, 0}},
		{100, 1, []int64{100}},
	}
	for _, tt := range tests {
		parts, err := New(tt.total, EUR).Split(tt.n)
		if err != nil || !reflect.DeepEqual(minors(parts), tt.want) {
			t.Errorf("Split(%d, %d) = %v, %v; want %v", tt.total, tt.n, minors(parts), err, tt.want)
		}
	}
	if _, err := New(100, EUR).Split(0); !errors.Is(err, ErrInvalidSplit) {
		t.Errorf("Split(0) err = %v", err)
	}
}

func TestAllocate(t *testing.T) {
	tests := []struct {
		total  int64
		ratios []int64
		want   []int64
	}{
		{100, []int64{70, 30}, []int64{70, 30}},
		{101, []int64{1, 1, 1}, []int64{34, 34, 33}},
		{5, []int64{0, 1, 1}, []int64{0, 3, 2}},
		{-101, []int64{1, 1, 1}, []int64{-34, -34, -33}},
		{math.MaxInt64, []int64{math.MaxInt64, 1}, []int64{math.MaxInt64, 0}},
	}
	for _, tt := range tests {
		parts, err := New(tt.total, EUR).Allocate(tt.ratios...)
		if err != nil || !reflect.DeepEqual(minors(parts), tt.want) {
			t.Errorf("Allocate(%d, %v) = %v, %v; want %v", tt.total, tt.ratios, minors(parts), err, tt.want)
		}
	}
	for _, bad := range [][]int64{nil, {0, 0}, {1, -1}} {
		if _, err := New(100, EUR).Allocate(bad...); !errors.Is(err, ErrInvalidSplit) {
			t.Errorf("Allocate(%v) err = %v", bad, err)
		}
	}
}
