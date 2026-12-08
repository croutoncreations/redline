// hostedsmoke exercises a deployed synthetic demo without printing credentials.
// It creates two disposable leases, verifies isolation, and releases both.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/croutoncreations/redline/internal/mobiledemo"
	core "github.com/croutoncreations/redline/mobile/core"
)

type fallback struct{ connection *core.RelayClient }

func (f fallback) Do(method, path, body string) (string, error) {
	return f.connection.Answer(method, path, body)
}
func (f fallback) DoFull(method, path, body string) (string, error) {
	return f.connection.AnswerFull(method, path, body)
}

func main() {
	endpoint := flag.String("endpoint", "https://redline-relay.croutonhq.com/v1/mobile/demo/session", "deployed HTTPS synthetic broker")
	flag.Parse()
	if err := check(*endpoint); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func check(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != mobiledemo.SessionPath {
		return errors.New("use an HTTPS demo session endpoint")
	}
	httpClient := &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	create := func() (mobiledemo.Lease, error) {
		response, err := httpClient.Post(endpoint, "application/json", nil)
		if err != nil {
			return mobiledemo.Lease{}, errors.New("HTTPS bootstrap request failed")
		}
		defer response.Body.Close()
		var lease mobiledemo.Lease
		if response.StatusCode != 201 {
			return lease, fmt.Errorf("HTTPS bootstrap returned HTTP %d", response.StatusCode)
		}
		if json.NewDecoder(io.LimitReader(response.Body, 16<<10)).Decode(&lease) != nil || lease.ReleaseToken == "" || !lease.ExpiresAt.After(time.Now()) {
			return lease, errors.New("invalid demo lease")
		}
		return lease, nil
	}
	release := func(lease mobiledemo.Lease) error {
		request, _ := http.NewRequest("DELETE", endpoint, nil)
		request.Header.Set("Authorization", "Bearer "+lease.ReleaseToken)
		response, err := httpClient.Do(request)
		if err != nil {
			return errors.New("demo release failed")
		}
		defer response.Body.Close()
		if response.StatusCode != 204 {
			return errors.New("demo release refused")
		}
		return nil
	}
	one, err := create()
	if err != nil {
		return err
	}
	defer release(one)
	two, err := create()
	if err != nil {
		return err
	}
	defer release(two)
	pair := func(lease mobiledemo.Lease) (*core.Client, *core.RelayClient, error) {
		parsed, err := core.ParsePairingURL(lease.PairingURL)
		if err != nil {
			return nil, nil, errors.New("invalid pairing URL")
		}
		var code core.PairingRequest
		if json.Unmarshal([]byte(parsed), &code) != nil || code.BaseURL != "" {
			return nil, nil, errors.New("expected relay-only pairing")
		}
		connection, err := core.DialRelay(code.RelayURL, code.RelaySession, code.DesktopKey)
		if err != nil {
			return nil, nil, errors.New("Noise relay connection failed")
		}
		credential, err := core.RedeemPairingVia("", code.PairingToken, fallback{connection})
		if err != nil {
			connection.Close()
			return nil, nil, errors.New("one-time pairing failed")
		}
		connection.SetAuthToken(credential)
		client := core.NewClient("", credential)
		client.SetRelayFallback(fallback{connection})
		return client, connection, nil
	}
	first, firstConnection, err := pair(one)
	if err != nil {
		return err
	}
	defer firstConnection.Close()
	second, secondConnection, err := pair(two)
	if err != nil {
		return err
	}
	defer secondConnection.Close()
	usage := func(client *core.Client) (core.UsageView, error) {
		raw, err := client.FetchUsage()
		var view core.UsageView
		if err != nil || json.Unmarshal([]byte(raw), &view) != nil || !view.Relayed || len(view.Providers) == 0 {
			return view, errors.New("relay usage fetch failed")
		}
		return view, nil
	}
	view, err := usage(first)
	if err != nil {
		return err
	}
	account := view.Providers[0].ID
	baseline, err := usage(second)
	if err != nil {
		return err
	}
	if first.ControlProvider(account, "pause") != nil {
		return errors.New("synthetic pause failed")
	}
	changed, err := usage(first)
	if err != nil {
		return err
	}
	unaffected, err := usage(second)
	if err != nil {
		return err
	}
	if !changed.Providers[0].Paused || unaffected.Providers[0].Paused != baseline.Providers[0].Paused {
		return errors.New("demo session isolation failed")
	}
	if _, err := second.FetchQueue(account); err != nil {
		return errors.New("relay queue fetch failed")
	}
	if _, err := second.FetchRuns(); err != nil {
		return errors.New("relay runs fetch failed")
	}
	var firstTasks, secondTasks core.TaskListView
	raw, err := first.FetchTasks()
	if err != nil || json.Unmarshal([]byte(raw), &firstTasks) != nil {
		return errors.New("relay tasks fetch failed")
	}
	taskID := ""
	for _, task := range firstTasks.Tasks {
		if task.Enabled {
			taskID = task.ID
			break
		}
	}
	if taskID == "" || first.ControlTask(taskID, "disable") != nil {
		return errors.New("synthetic task disable failed")
	}
	raw, err = first.FetchTasks()
	if err != nil || json.Unmarshal([]byte(raw), &firstTasks) != nil {
		return errors.New("changed tasks fetch failed")
	}
	raw, err = second.FetchTasks()
	if err != nil || json.Unmarshal([]byte(raw), &secondTasks) != nil {
		return errors.New("isolated tasks fetch failed")
	}
	changedTask, unchangedTask := false, false
	for _, task := range firstTasks.Tasks {
		if task.ID == taskID {
			changedTask = !task.Enabled
		}
	}
	for _, task := range secondTasks.Tasks {
		if task.ID == taskID {
			unchangedTask = task.Enabled
		}
	}
	if !changedTask || !unchangedTask {
		return errors.New("task controls are not isolated")
	}
	if first.ControlTask(taskID, "enable") != nil {
		return errors.New("synthetic task enable failed")
	}
	var runs core.RunListView
	raw, err = first.FetchRuns()
	if err != nil || json.Unmarshal([]byte(raw), &runs) != nil || len(runs.Runs) == 0 {
		return errors.New("run activity fetch failed")
	}
	runID := runs.Runs[0].ID
	if _, err := first.FetchRunEvents(runID); err != nil {
		return errors.New("run timeline fetch failed")
	}
	if first.MarkRunRead(runID) != nil || first.MarkAllRunsRead() != nil {
		return errors.New("run read markers failed")
	}
	raw, err = first.FetchRuns()
	if err != nil || json.Unmarshal([]byte(raw), &runs) != nil {
		return errors.New("read runs fetch failed")
	}
	for _, run := range runs.Runs {
		if run.Unread {
			return errors.New("run read marker was not persisted")
		}
	}
	if err := release(one); err != nil {
		return err
	}
	if _, err := first.FetchUsage(); err == nil {
		return errors.New("released demo remained reachable")
	}
	if _, err := usage(second); err != nil {
		return err
	}
	if err := release(two); err != nil {
		return err
	}
	fmt.Println("PASS: HTTPS bootstrap, Noise pairing, usage/queue/runs, task enable/disable, timelines/read markers, isolated state, and release revocation.")
	return nil
}
