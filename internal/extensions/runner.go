package extensions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"see/internal/config"
	"see/internal/proc"
	"see/internal/secrets"
)

const (
	defaultCmdTimeout = 30 * time.Second
	maxCmdOutputBytes = 1 << 20
)

// RunCommand executes a declared extension command inside a short-lived
// controlled subprocess after verifying capability grants and executable safety.
func RunCommand(ctx context.Context, st *config.State, ext *Extension, cmdID string, inputs map[string]string, workdir string, workspaceRoots []string, sec *secrets.Store) (string, error) {
	if ext == nil {
		return "", errors.New("nil extension")
	}
	var spec *CommandContrib
	for i := range ext.Manifest.Commands {
		if ext.Manifest.Commands[i].ID == cmdID {
			spec = &ext.Manifest.Commands[i]
			break
		}
	}
	if spec == nil {
		return "", fmt.Errorf("unknown command %q in extension %s", cmdID, ext.Manifest.ID)
	}
	if len(spec.Command) == 0 {
		return "", fmt.Errorf("empty command argv for %q", cmdID)
	}

	required := []Capability{CapExec}
	if spec.OnSave {
		required = append(required, CapOnSave)
	}
	if len(ext.Manifest.SecretKeys) > 0 {
		required = append(required, CapSecrets)
	}
	for _, cap := range required {
		switch Check(st, ext, cap) {
		case GrantAllowed:
		case GrantPartiallySuspended:
			return "", fmt.Errorf("%w: %s", ErrGrantSuspended, cap)
		default:
			return "", fmt.Errorf("%w: %s", ErrCapabilityNotGranted, cap)
		}
	}

	exe, err := exec.LookPath(spec.Command[0])
	if err != nil {
		return "", err
	}
	for _, root := range workspaceRoots {
		if err := proc.ValidateExecutable(root, exe); err != nil {
			return "", err
		}
	}

	args := make([]string, 0, len(spec.Command)-1)
	for _, a := range spec.Command[1:] {
		args = append(args, substituteInputs(a, inputs))
	}

	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultCmdTimeout)
		defer cancel()
	}

	cmd := proc.CommandContext(ctx, exe, args...)
	if workdir != "" {
		cmd.Dir = workdir
	}
	env := os.Environ()
	for k, v := range spec.Env {
		env = append(env, k+"="+substituteInputs(v, inputs))
	}
	var extraSecrets []string
	if sec != nil && Check(st, ext, CapSecrets) == GrantAllowed {
		for _, k := range ext.Manifest.SecretKeys {
			if val, err := sec.Get(ext.Manifest.ID, k); err == nil {
				env = append(env, k+"="+val)
				extraSecrets = append(extraSecrets, val)
			}
		}
	}
	cmd.Env = env

	out := proc.NewTailWithSecrets(maxCmdOutputBytes, cmd.Env, extraSecrets)
	cmd.Stdout = out
	cmd.Stderr = out
	err = cmd.Run()
	output := out.String()
	if err != nil {
		return output, fmt.Errorf("%w: %s", err, strings.TrimSpace(output))
	}
	return output, nil
}

func substituteInputs(s string, inputs map[string]string) string {
	for k, v := range inputs {
		s = strings.ReplaceAll(s, "${input:"+k+"}", v)
	}
	return s
}
