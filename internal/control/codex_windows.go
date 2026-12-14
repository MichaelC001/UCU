package control

import (
	"log"
	"time"

	"ucu/internal/agents"
)

func (c *Controller) syncCodexIntegration() error {
	c.mu.Lock()
	c.reload()
	setting, err := c.cfg.DisableCodexDesktopComputerUse, c.cfgErr
	c.mu.Unlock()
	if err != nil {
		return err
	}
	return agents.ReconcileCodex(setting == nil || *setting)
}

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
				log.Printf("setting up Codex desktop: %v", err)
				lastError = err.Error()
			}
			<-ticker.C
		}
	}()
}
