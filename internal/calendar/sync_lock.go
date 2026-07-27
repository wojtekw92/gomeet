package calendar

import "sync"

var sourceSyncLocks sync.Map

func LockSourceSync(sourceUID string) func() {
	value, _ := sourceSyncLocks.LoadOrStore(sourceUID, &sync.Mutex{})
	mutex := value.(*sync.Mutex)
	mutex.Lock()
	return mutex.Unlock
}
