package lite

import (
	"testing"
	"time"
)

func TestNumbersAndTimesAreReadable(t *testing.T) {
	for n, want := range map[int64][2]string{
		0: {"0", "0"}, 999: {"999", "999"}, 9105: {"9,105", "9,105"}, 131072: {"131,072", "131k"}, 999_499: {"999,499", "999k"},
		999_500: {"999,500", "1.0M"}, 3575762: {"3,575,762", "3.6M"}, 9_960_000: {"9,960,000", "10M"},
		397348075: {"397,348,075", "397M"}, 1_500_000_000: {"1,500,000,000", "1,500M"}, -1000: {"-1,000", "-1,000"}, -100: {"-100", "-100"},
	} {
		if group(n) != want[0] || short(n) != want[1] {
			t.Errorf("%d = %q, %q, want %q", n, group(n), short(n), want)
		}
	}
	for d, want := range map[time.Duration]string{
		-time.Second: "just now", 59 * time.Second: "just now", 90 * time.Second: "1 min ago", time.Hour: "1 hour ago",
		47 * time.Hour: "47 hours ago", 49 * time.Hour: "2 days ago",
	} {
		if got := ago(d); got != want {
			t.Errorf("%v = %q, want %q", d, got, want)
		}
	}
	for f, want := range map[float64]string{1: "100%", 0.999: "99%", 0.57: "57%", 0: "0%"} {
		if got := percent(f); got != want {
			t.Errorf("%v = %q, want %q", f, got, want)
		}
	}
}
