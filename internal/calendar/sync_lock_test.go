package calendar

import (
	"testing"
	"time"
)

func TestLockSourceSyncSerializesSameSource(t *testing.T) {
	unlock := LockSourceSync("source")
	acquired := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		unlockSecond := LockSourceSync("source")
		close(acquired)
		unlockSecond()
	}()

	select {
	case <-acquired:
		t.Fatalf("second sync acquired the source lock too early")
	case <-time.After(20 * time.Millisecond):
	}
	unlock()
	select {
	case <-acquired:
	case <-time.After(time.Second):
		t.Fatalf("second sync did not acquire the released source lock")
	}
	<-done
}
