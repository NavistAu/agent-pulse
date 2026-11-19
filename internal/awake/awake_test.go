package awake

import (
	"testing"
	"time"
)

func TestParseBattery(t *testing.T) {
	b, ok := ParseBattery("Now drawing from 'Battery Power'\n -InternalBattery-0 (id=1)\t18%; discharging; 0:40 remaining present: true\n")
	if !ok || b.Percent != 18 || !b.OnBattery {
		t.Fatalf("%+v", b)
	}
	b, _ = ParseBattery("Now drawing from 'AC Power'\n -InternalBattery-0 (id=1)\t100%; charged; 0:00 remaining present: true\n")
	if b.Percent != 100 || b.OnBattery {
		t.Fatalf("%+v", b)
	}
	if _, ok := ParseBattery("No batteries"); ok {
		t.Fatal("a desktop has no reading")
	}
}

func TestSleepAtLowBatteryOrWhenNothingWorks(t *testing.T) {
	for _, c := range []struct {
		b    Battery
		idle time.Duration
		want bool
	}{
		{Battery{21, true}, 0, false},
		{Battery{20, true}, 0, true},
		{Battery{5, false}, 0, false}, // charging: battery does not matter
		{Battery{90, true}, 29 * time.Minute, false},
		{Battery{90, false}, 30 * time.Minute, true},
	} {
		if got, _ := Sleep(c.b, c.idle); got != c.want {
			t.Errorf("%+v %v: got %v", c.b, c.idle, got)
		}
	}
}
