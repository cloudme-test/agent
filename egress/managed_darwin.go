package egress

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// managed asks the system whether an organisation manages this Mac: ErrManaged, or
// ErrUnchecked when its answer is none. The system's own program tells it to any
// account. Only a clear no lets the option pass: it must not lead past an employer's
// or a school's VPN.
func managed() error {
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, "/usr/bin/profiles", "status", "-type", "enrollment")
	cmd.Env = []string{"LANG=C"}
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("%w (%v)", ErrUnchecked, err)
	}
	return enrollment(string(out))
}

// enrollment reads the program's answer: a yes in either of its two lines is one, and
// both have to be there and say No for a no.
func enrollment(out string) error {
	said := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			said[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	dep, mdm := said["Enrolled via DEP"], said["MDM enrollment"]
	switch {
	case strings.HasPrefix(dep, "Yes"), strings.HasPrefix(mdm, "Yes"):
		return ErrManaged
	case dep == "No" && mdm == "No":
		return nil
	}
	return ErrUnchecked
}
