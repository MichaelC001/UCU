package control

import (
	"log"
	"time"

	"ucu/internal/agents"
)

func (c *Controller) syncCodexIntegration() error { return agents.ReconcileCodexApproval() }

func (c *Controller) startCodexIntegration() {
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		lastError := ""
		for {
			err := c.syncCodexIntegration()
			if err == nil {
				lastError = ""
			} else if err.Error() != lastError {
				lastError = err.Error()
				log.Printf("setting up Codex tool approval: %v", err)
			}
			<-ticker.C
		}
	}()
}
