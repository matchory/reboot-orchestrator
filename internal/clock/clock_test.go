package clock

import (
	"context"
	"testing"
	"time"
)

func TestFakeSleepAdvances(t *testing.T) {
	f := &Fake{T: time.Unix(0, 0)}
	if err := f.Sleep(context.Background(), time.Minute); err != nil {
		t.Fatal(err)
	}
	if !f.Now().Equal(time.Unix(60, 0)) || len(f.Sleeps) != 1 || f.Sleeps[0] != time.Minute {
		t.Errorf("%v %v", f.T, f.Sleeps)
	}
}

func TestRealSleepCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := (Real{}).Sleep(ctx, time.Hour); err == nil {
		t.Error("want ctx error")
	}
}
