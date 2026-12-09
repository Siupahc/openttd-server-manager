package admin

import "testing"

func TestFormatEconDate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		date uint32
		want string
	}{
		{0, "0000-01-01"},
		{29, "0000-01-30"},
		{30, "0000-02-01"},
		{359, "0000-12-30"},
		{360, "0001-01-01"},
		{1950 * 360, "1950-01-01"},
		{1950*360 + 30*5 + 14, "1950-06-15"},
		{1950*360 + 359, "1950-12-30"},
		{12000*360 + 30*11 + 29, "12000-12-30"},
	} {
		if got := FormatEconDate(tc.date); got != tc.want {
			t.Errorf("FormatEconDate(%d) = %s, want %s", tc.date, got, tc.want)
		}
	}
}
