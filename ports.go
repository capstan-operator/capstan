package operator

import (
	"context"
	"fmt"
	"net"
	"strconv"
)

const (
	metricsFlag = "metrics-port"
	healthFlag  = "health-port"
	webhookFlag = "webhook-port"
	debugFlag   = "debug-port"
)

type portsKey struct{}

type ports struct{ metrics, health, webhook, debug int }

func withPorts(ctx context.Context, p ports) context.Context {
	return context.WithValue(ctx, portsKey{}, p)
}

func portsFrom(ctx context.Context) (ports, bool) {
	p, ok := ctx.Value(portsKey{}).(ports)

	return p, ok
}

func portAddr(port int) string {
	if port == 0 {
		return "0"
	}

	return ":" + strconv.Itoa(port)
}

func checkPortFree(port int, flag string) error {
	if port <= 0 {
		return nil
	}
	l, err := net.Listen("tcp", portAddr(port))
	if err != nil {
		return fmt.Errorf("port %d is in use: pass --%s", port, flag)
	}

	return l.Close()
}

func checkPorts(p ports, serveWebhooks bool) error {
	if err := checkPortFree(p.metrics, metricsFlag); err != nil {
		return err
	}
	if err := checkPortFree(p.health, healthFlag); err != nil {
		return err
	}
	if err := checkPortFree(p.debug, debugFlag); err != nil {
		return err
	}
	if serveWebhooks {
		return checkPortFree(p.webhook, webhookFlag)
	}

	return nil
}
