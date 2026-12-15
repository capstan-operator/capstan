package diag

import (
	"fmt"
	"net"
	"strings"
)

func NotInProject(cause error) *Diagnostic {
	return &Diagnostic{
		Message: "not in a capstan project",
		Cause:   cause,
		Notes:   []string{"a project is a folder whose go.mod requires github.com/capstan-operator/capstan"},
		Helps: []string{
			"run `capstan new <name>` to create a project",
			"or go to the folder of your project and run the command again",
		},
	}
}

func NoPackage(pattern string, cause error) *Diagnostic {
	return &Diagnostic{
		Message: fmt.Sprintf("no package matches %s", pattern),
		Cause:   cause,
		Helps:   []string{"run `go list ./...` to see the packages of the module"},
	}
}

func NoCluster(cause error, flags bool) *Diagnostic {
	d := &Diagnostic{
		Message: "no cluster reachable",
		Cause:   cause,
		Notes:   []string{"the cluster comes from the kubeconfig, which is KUBECONFIG or ~/.kube/config"},
		Helps:   []string{"create a local cluster with `kind create cluster`"},
	}
	if flags {
		d.Helps = append(d.Helps, "or pass --kubeconfig and --context to pick a cluster you have")
	} else {
		d.Helps = append(d.Helps, "or set KUBECONFIG to the kubeconfig of a cluster you have")
	}

	return d
}

func PortInUse(args []string, port int, flag string) *Diagnostic {
	typed := strings.Join(append([]string{"capstan"}, args...), " ")
	d := &Diagnostic{
		Message:  fmt.Sprintf("port %d is in use", port),
		Location: typed,
		Notes:    []string{fmt.Sprintf("another program listens on port %d, so --%s cannot use it", port, flag)},
	}
	free, err := freePort()
	if err != nil {
		d.Helps = []string{fmt.Sprintf("run the command again with another port, such as --%s=<free port>", flag)}

		return d
	}
	again := append(withoutFlag(args, flag), fmt.Sprintf("--%s=%d", flag, free))
	d.Helps = []string{"run the same command with a free port: " + strings.Join(append([]string{"capstan"}, again...), " ")}

	return d
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = l.Close() }()

	return l.Addr().(*net.TCPAddr).Port, nil
}

func withoutFlag(args []string, flag string) []string {
	var kept []string
	for i := 0; i < len(args); i++ {
		arg := strings.TrimLeft(args[i], "-")
		switch {
		case args[i] == "--"+flag || args[i] == "-"+flag:
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
			}
		case strings.HasPrefix(arg, flag+"=") && strings.HasPrefix(args[i], "-"):
		default:
			kept = append(kept, args[i])
		}
	}

	return kept
}
