package cli

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/croutoncreations/redline/internal/apiclient"
)

const (
	accountsApplied    = "The running Redline service is using this change now."
	accountsNotApplied = "Redline uses this change when its service next starts. If it is running now, restart it."
)

// reloadAccounts asks the running service to apply an accounts file this
// command just changed, and says what happened. The service at the default
// address may belong to another config, so it is asked which file it uses
// before anything else.
func reloadAccounts(client apiclient.Client, path string) string {
	// A service creates its token on first start, so without one there is
	// nothing for this config to talk to.
	if client.Token == "" {
		return accountsNotApplied
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var response cliAccounts
	if err := client.Do(ctx, http.MethodGet, "/v1/accounts", nil, &response); err != nil || !sameFile(response.AccountsFile, path) {
		return accountsNotApplied
	}
	if err := client.Do(ctx, http.MethodPost, "/v1/accounts/reload", nil, &response); err != nil {
		return "The change is saved, but the running service did not apply it: " + err.Error() + "\nRestart Redline to apply it."
	}
	return accountsApplied
}

func sameFile(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
}
