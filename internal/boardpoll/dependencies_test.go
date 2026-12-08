package boardpoll

import (
	"os/exec"
	"strings"
	"testing"
)

func TestPollerHasNoModelOrBrowserDependencies(t *testing.T) {
	command := exec.Command("go", "list", "-deps", ".")
	output, err := command.Output()
	if err != nil {
		t.Fatalf("list poller dependencies: %v", err)
	}
	prohibited := []string{"karun.tech/jobagent/internal/platform/llm", "karun.tech/jobagent/internal/browser", "github.com/openai/", "github.com/chromedp/", "github.com/playwright-community/"}
	for _, dependency := range strings.Fields(string(output)) {
		for _, prefix := range prohibited {
			if dependency == prefix || strings.HasPrefix(dependency, prefix) {
				t.Errorf("poller dependency %q is prohibited", dependency)
			}
		}
	}
}
