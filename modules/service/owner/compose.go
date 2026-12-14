package owner

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

// Compose reads every service of a file, so it asks for variables of services
// that are not this copy. They get a stand-in: only the copy is stopped or
// started, and a stand-in that would reach the copy itself is refused.
const standIn = "unused-by-this-copy"

var missing = regexp.MustCompile(
	`required variable ([A-Za-z_][A-Za-z0-9_]*) is missing`,
)

func run(dir string, env []string, name string, args ...string) (
	[]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	return cmd.CombinedOutput()
}

func (c *Copy) compose(args ...string) (string, error) {
	base := []string{
		"compose", "-p", c.Project, "--env-file", c.EnvFile,
	}
	for _, f := range c.ComposeFiles {
		base = append(base, "-f", f)
	}
	var env []string
	call := func(args ...string) (string, error) {
		for {
			out, err := c.Run(
				c.Dir, env, "docker", append(base[:len(base):len(base)],
					args...)...,
			)
			if err == nil {
				return string(out), nil
			}
			found := missing.FindSubmatch(out)
			if found == nil || len(env) > 100 {
				lines := strings.Split(strings.TrimSpace(string(out)), "\n")
				return "", fmt.Errorf(
					"docker compose %s: %s", args[0], lines[len(lines)-1],
				)
			}
			env = append(env, string(found[1])+"="+standIn)
		}
	}
	definition, err := call("config", c.Service)
	if err != nil {
		return "", err
	}
	if strings.Contains(definition, standIn) {
		return "", fmt.Errorf(
			"the copy needs a variable that %s does not give: set it in the "+
				"shell and try again", c.EnvFile,
		)
	}
	return call(args...)
}
