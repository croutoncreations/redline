package core

import (
	"context"
	"encoding/json"
	"net/url"
)

// FetchEfficiency returns the desktop's allowance-efficiency report unchanged.
// reportRange is "last", "4", "12" or "all" (4 or 12 of each account's own windows: weeks, or months for monthly accounts); excludeEarly leaves windows
// ended by an early reset out. An older desktop answers a typed 404.
func (c *Client) FetchEfficiency(reportRange string, excludeEarly bool) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()
	query := url.Values{"range": {reportRange}}
	if excludeEarly {
		query.Set("exclude_early", "true")
	}
	var payload json.RawMessage
	if err := c.get(ctx, "/v1/metrics/efficiency?"+query.Encode(), &payload); err != nil {
		return "", err
	}
	return string(payload), nil
}
