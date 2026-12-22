//go:build unix

package upgrade

import "syscall"

// execve replaces the process with path. args is the process's own argument
// list (os.Args): its first element, the old program name, is replaced by path.
func execve(path string, args []string, env []string) error {
	argv := []string{path}
	if len(args) > 1 {
		argv = append(argv, args[1:]...)
	}
	return syscall.Exec(path, argv, env)
}
