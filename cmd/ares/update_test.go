package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestUpdateIsLocal(t *testing.T) {
	if os.Getenv("TEST_UPDATE_USAGE") == "1" {
		os.Args = []string{"ares", "update", "--peer", "other"}
		main()
		return
	}
	c := exec.Command(os.Args[0], "-test.run=^TestUpdateIsLocal$")
	c.Env = append(os.Environ(), "TEST_UPDATE_USAGE=1")
	b, err := c.CombinedOutput()
	if err == nil || !strings.Contains(string(b), "usage: ares update") {
		t.Fatal(err, string(b))
	}
}
