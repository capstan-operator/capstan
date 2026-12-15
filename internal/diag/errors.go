package diag

import (
	"fmt"
	"net"
	"strings"

	"k8s.io/client-go/tools/clientcmd"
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

func NoGoModule(cause error) *Diagnostic {
	return &Diagnostic{
		Message: "no Go module found",
		Cause:   cause,
		Notes:   []string{"capstan test runs from a folder with a go.mod, or from a folder below one"},
		Helps:   []string{"run capstan test from your project folder"},
	}
}

func NoKubeconfig(cause error, flags bool) *Diagnostic {
	d := &Diagnostic{
		Message: "no kubeconfig found",
		Cause:   cause,
		Notes:   []string{"capstan reads the kubeconfig from KUBECONFIG, or from ~/.kube/config when KUBECONFIG is not set"},
	}
	if flags {
		d.Helps = []string{"pass --kubeconfig with the path of a kubeconfig file", "or set KUBECONFIG to the path of one"}
	} else {
		d.Helps = []string{"set KUBECONFIG to the path of a kubeconfig file"}
	}
	d.Helps = append(d.Helps, "or create a local cluster with `kind create cluster`, which writes ~/.kube/config")

	return d
}

func Cluster(cause error, flags bool) *Diagnostic {
	if clientcmd.IsEmptyConfig(cause) {
		return NoKubeconfig(nil, flags)
	}

	return NoCluster(cause, flags)
}

func UnknownCommand(name string, suggestions []string) *Diagnostic {
	d := &Diagnostic{Message: fmt.Sprintf("unknown command %q", name)}
	if len(suggestions) > 0 {
		d.Helps = append(d.Helps, "did you mean `capstan "+suggestions[0]+"`?")
	}
	d.Helps = append(d.Helps, "run `capstan list` to see every command")

	return d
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
