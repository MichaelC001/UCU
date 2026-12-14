package platform

import "testing"

// A goroutine's stack moves when it grows. When it grew inside a call to Windows, the answer
// went to where the stack had been: lost here, and once the end of the background program
// (2026-12-12). The same call is made with ever less of the stack left, so that it grows at
// each point of the call.
func TestAnswersWhileTheStackGrows(t *testing.T) {
	c, err := automation()
	if err != nil {
		t.Fatal(err)
	}
	const depths = 1500
	lost := 0
	for n := range depths {
		answered := make(chan bool)
		go func() {
			deeper(n, func() {
				again := c.obj.queryInterface(&iidIUIAutomation2)
				answered <- again != nil
				if again != nil {
					again.release()
				}
			})
		}()
		if !<-answered {
			lost++
		}
	}
	if lost > 0 {
		t.Errorf("%d of %d answers lost", lost, depths)
	}
}

//go:noinline
func deeper(n int, f func()) byte {
	var pad [32]byte
	if n == 0 {
		f()
		return 0
	}
	pad[n%len(pad)] = deeper(n-1, f)
	return pad[(n+1)%len(pad)]
}
