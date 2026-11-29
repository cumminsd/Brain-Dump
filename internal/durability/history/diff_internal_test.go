package history

import (
	"fmt"
	"runtime"
	"testing"
)

func numberedLines(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("line %d", i)
	}
	return out
}

// applyOps rebuilds the new sequence from diff ops and checks old/new reconstruction.
func applyOps(t *testing.T, a, b []string, ops []DiffLine) {
	t.Helper()
	var oldRe, newRe []string
	for _, op := range ops {
		switch op.Kind {
		case DiffEqual:
			oldRe = append(oldRe, op.Text)
			newRe = append(newRe, op.Text)
		case DiffDelete:
			oldRe = append(oldRe, op.Text)
		case DiffInsert:
			newRe = append(newRe, op.Text)
		}
	}
	if fmt.Sprint(oldRe) != fmt.Sprint(a) {
		t.Fatalf("old side not reconstructed")
	}
	if fmt.Sprint(newRe) != fmt.Sprint(b) {
		t.Fatalf("new side not reconstructed")
	}
}

func TestMyersDiff_LargeSparseEditsAllocateBounded(t *testing.T) {
	a := numberedLines(5000)
	b := append([]string(nil), a...)
	// Scatter a handful of edits so prefix/suffix trimming cannot help.
	b[100] = "changed 100"
	b[2500] = "changed 2500"
	b = append(b[:4000], b[4001:]...)
	b = append(b[:4500], append([]string{"inserted"}, b[4500:]...)...)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	ops := myersDiff(a, b)
	runtime.ReadMemStats(&after)

	applyOps(t, a, b, ops)

	allocated := after.TotalAlloc - before.TotalAlloc
	// Full-width trace copies would need ~(2*(N+M)+1)*8*D bytes (hundreds of MB).
	if allocated > 4<<20 {
		t.Fatalf("myersDiff allocated %d bytes for a sparse 5000-line diff; want < 4MiB", allocated)
	}
}

func TestMyersDiff_SmallCasesCorrect(t *testing.T) {
	cases := []struct{ a, b []string }{
		{[]string{"a", "b", "c"}, []string{"a", "x", "c"}},
		{[]string{"a", "b", "c", "d"}, []string{"d", "c", "b", "a"}},
		{[]string{"a"}, []string{"b"}},
		{[]string{"a", "b"}, []string{"a", "b", "c", "d"}},
		{[]string{"x", "a", "b"}, []string{"a", "b"}},
	}
	for i, tc := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			applyOps(t, tc.a, tc.b, myersDiff(tc.a, tc.b))
		})
	}
}
