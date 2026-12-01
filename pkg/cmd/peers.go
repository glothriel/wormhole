package cmd

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/urfave/cli/v2"
)

// basicAuthNotEnabledMessage is part of the error returned by pkg/api's RequireBasicAuth
// when the server runs without basic auth credentials.
const basicAuthNotEnabledMessage = "Basic authentication is required but not enabled"

const maxErrorBodyBytes = 64 * 1024

// defaultServerAPIURL is the API address of a server running in the same pod; the API listens on :8082.
const defaultServerAPIURL = "http://localhost:8082"

var serverAPIURLFlag *cli.StringFlag = &cli.StringFlag{
	Name:    "server-api-url",
	Usage:   "URL of the wormhole server's HTTP API",
	EnvVars: []string{"WORMHOLE_API_URL"},
	Value:   defaultServerAPIURL,
}

var peersDeleteCommand *cli.Command = &cli.Command{
	Name:      "delete",
	Usage:     "Removes a peer from a running wormhole server, so a client with this name can pair again",
	ArgsUsage: "<name>",
	Flags: []cli.Flag{
		serverAPIURLFlag,
		basicAuthUsernameFlag,
		basicAuthPasswordFlag,
	},
	Action: func(c *cli.Context) error {
		if c.NArg() != 1 || c.Args().First() == "" {
			_ = cli.ShowSubcommandHelp(c)
			return fmt.Errorf("exactly one argument, the peer name, is required")
		}
		name := c.Args().First()
		client := &http.Client{Timeout: 30 * time.Second}
		if err := deletePeer(
			client,
			c.String(serverAPIURLFlag.Name),
			c.String(basicAuthUsernameFlag.Name),
			c.String(basicAuthPasswordFlag.Name),
			name,
		); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(c.App.Writer, "Peer %s deleted\n", name)
		return nil
	},
}

var peersCommand *cli.Command = &cli.Command{
	Name:        "peers",
	Usage:       "Manages the peers of a running wormhole server",
	Subcommands: []*cli.Command{peersDeleteCommand},
}

func deletePeer(client *http.Client, apiURL, username, password, name string) error {
	endpoint := strings.TrimRight(apiURL, "/") + "/api/peers/v1/" + url.PathEscape(name)
	req, err := http.NewRequest(http.MethodDelete, endpoint, nil)
	if err != nil {
		return fmt.Errorf("failed to create the request to %s: %w", endpoint, err)
	}
	if username != "" || password != "" {
		req.SetBasicAuth(username, password)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to delete peer %s: %w", name, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	if readErr != nil {
		return fmt.Errorf(
			"failed to delete peer %s: server responded with %s (failed to read the body: %v)",
			name, resp.Status, readErr,
		)
	}
	errText := fmt.Sprintf(
		"failed to delete peer %s: server responded with %s: %s",
		name, resp.Status, strings.TrimSpace(string(body)),
	)
	if strings.Contains(string(body), basicAuthNotEnabledMessage) {
		errText += "; the server has no basic auth credentials, set server.basicAuth.username and " +
			"server.basicAuth.password in the Helm values and upgrade the release"
	}
	if resp.StatusCode == http.StatusUnauthorized {
		errText += "; check --basic-auth-username and --basic-auth-password " +
			"(env BASIC_AUTH_USERNAME / BASIC_AUTH_PASSWORD)"
	}
	return fmt.Errorf("%s", errText)
}
