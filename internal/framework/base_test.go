package framework

import (
	"reflect"
	"testing"
)

func TestDifference(t *testing.T) {
	t.Parallel()

	if got, want := Difference([]string{"a", "b", "c"}, []string{"b"}), []string{"a", "c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Difference() = %v, want %v", got, want)
	}
	if got := Difference([]string{"a"}, []string{"a"}); len(got) != 0 {
		t.Errorf("Difference() = %v, want none", got)
	}
}

func TestChunks(t *testing.T) {
	t.Parallel()

	if got, want := Chunks([]string{"a", "b", "c", "d", "e"}, 2), [][]string{{"a", "b"}, {"c", "d"}, {"e"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("Chunks() = %v, want %v", got, want)
	}
	if got, want := Chunks([]string{"a", "b"}, 2), [][]string{{"a", "b"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("Chunks() = %v, want %v", got, want)
	}
	if got := Chunks(nil, 2); len(got) != 0 {
		t.Errorf("Chunks() = %v, want none", got)
	}
}
