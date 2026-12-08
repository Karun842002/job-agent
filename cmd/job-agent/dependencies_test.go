package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestProductionCommandsHaveNoModelOrBrowserDependencies(t *testing.T) {
	output, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	forbidden := []string{"karun.tech/jobagent/internal/platform/llm", "karun.tech/jobagent/internal/browser", "github.com/openai/", "github.com/chromedp/", "github.com/playwright-community/", "go.temporal.io/"}
	for _, dep := range strings.Fields(string(output)) {
		for _, prefix := range forbidden {
			if dep == prefix || strings.HasPrefix(dep, prefix) {
				t.Errorf("prohibited dependency %q", dep)
			}
		}
	}
}
