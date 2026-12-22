package main

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/rs/zerolog"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/transport"
)

// newClients returns a client per kubeconfig context: the comma-separated
// names, or all of them if names is empty.
func newClients(kubeconfig, names string, log zerolog.Logger) (map[string]kubernetes.Interface, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = kubeconfig
	config, err := rules.Load()
	if err != nil {
		return nil, fmt.Errorf("load kubeconfig: %w", err)
	}

	contexts := slices.Collect(maps.Keys(config.Contexts))
	if names != "" {
		contexts = strings.Split(names, ",")
	}
	if len(contexts) == 0 {
		return nil, errors.New("kubeconfig has no contexts")
	}

	clients := make(map[string]kubernetes.Interface, len(contexts))
	for _, name := range contexts {
		if config.Contexts[name] == nil { // client-go would take "" as the current context
			return nil, fmt.Errorf("context %q is not in the kubeconfig", name)
		}
		restConfig, err := clientcmd.NewNonInteractiveClientConfig(*config, name, &clientcmd.ConfigOverrides{}, rules).ClientConfig()
		if err != nil {
			return nil, fmt.Errorf("context %q: %w", name, err)
		}
		restConfig.Wrap(logUnreachable(log.With().Str("component", "client").Str("cluster", name).Logger()))
		if clients[name], err = kubernetes.NewForConfig(restConfig); err != nil {
			return nil, fmt.Errorf("context %q: %w", name, err)
		}
	}
	return clients, nil
}

// logUnreachable logs requests that get no response, because client-go reports
// refused connections only at debug level.
func logUnreachable(log zerolog.Logger) transport.WrapperFunc {
	return func(next http.RoundTripper) http.RoundTripper {
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			resp, err := next.RoundTrip(r)
			if err != nil && r.Context().Err() == nil {
				log.Warn().Err(err).Msg("cluster unreachable")
			}
			return resp, err
		})
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
