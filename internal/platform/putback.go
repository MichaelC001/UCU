package platform

import "sync"

// putBacks counts, by app, how often a window UCU worked in came in front of the user's and
// was sent back: the agent is told when it happened during its action.
var putBacks struct {
	sync.Mutex
	of map[int]int
}

func NotePutBack(pid int) {
	putBacks.Lock()
	defer putBacks.Unlock()
	if putBacks.of == nil {
		putBacks.of = map[int]int{}
	}
	putBacks.of[pid]++
}

func PutBacks(pid int) int {
	putBacks.Lock()
	defer putBacks.Unlock()
	return putBacks.of[pid]
}
