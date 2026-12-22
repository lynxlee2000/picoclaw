package transcript

import "testing"

func TestDistinctToolExplanation(t *testing.T) {
	for _, tc := range []struct{ body, explanation, want string }{
		{"Read file", "Read file", ""},
		{"", ContinuationHint + ": 测试下a2ui", ""},
		{" Read file ", "Read\n  file", ""},
		{"Read file", "Check permissions", "Check permissions"},
		{"", "Read file", "Read file"},
		{"Read file", "", ""},
	} {
		if got := DistinctToolExplanation(tc.body, tc.explanation); got != tc.want {
			t.Errorf("DistinctToolExplanation(%q, %q) = %q, want %q", tc.body, tc.explanation, got, tc.want)
		}
	}
}
