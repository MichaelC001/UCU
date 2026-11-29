package engine

import (
	"log"
	"os"
	"time"
)

var tracing = os.Getenv("UCU_DEBUG") == "1"

// trace logs how long a step took when UCU_DEBUG=1 (to the daemon log).
func trace(step string, start time.Time) {
	if tracing {
		log.Printf("%-24s %6.0f ms", step, float64(time.Since(start).Microseconds())/1000)
	}
}
