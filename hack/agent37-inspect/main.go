// Command agent37-inspect checks read access without starting or waking a VM.
// No instance identifiers, metadata, credentials or response bodies are printed.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

const responseLimit = 8 << 20

type report struct {
	ObservedAt time.Time `json:"observedAt"`
	Provider   string    `json:"provider"`
	Scope      string    `json:"scope"`
	Listed     int       `json:"listed"`
	Running    int       `json:"running"`
	Usage      []day     `json:"usage,omitempty"`
}

type day struct {
	Date             string `json:"date"`
	ComputeUSDMicros int64  `json:"computeUsdMicros,string"`
	AwakeMinutes     int64  `json:"awakeMinutes,string"`
}

type client struct {
	key       string
	transport http.RoundTripper
}

func main() {
	days := flag.Int("usage-days", 0, "Include the last 1 to 90 complete UTC days of workspace compute usage (0 skips billing)")
	envFile := flag.String("env-file", "", "Read the Agent37 credential only from this file instead of the process environment")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	key, err := credential(*envFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	c := client{key: key}
	r, err := c.inspect(context.Background(), time.Now(), *days)
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(r)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func (c client) inspect(ctx context.Context, now time.Time, days int) (report, error) {
	if c.key == "" {
		return report{}, errors.New("set AGENT37_API_KEY or AGENT37_API_TOKEN in the selected source")
	}
	if days < 0 || days > 90 {
		return report{}, errors.New("usage-days must be between 0 and 90")
	}
	r, err := c.inventory(ctx, now.UTC())
	if err != nil {
		return report{}, err
	}
	if days > 0 {
		r.Usage, err = c.usage(ctx, r.ObservedAt, days)
		if err != nil {
			return report{}, err
		}
	}
	return r, nil
}

func (c client) inventory(ctx context.Context, now time.Time) (report, error) {
	var list struct {
		Data []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := c.get(ctx, "instances", &list); err != nil {
		return report{}, err
	}
	if list.Data == nil {
		return report{}, errors.New("Agent37 inventory is missing")
	}
	r := report{ObservedAt: now, Provider: "agent37", Scope: "workspace", Listed: len(list.Data)}
	seen := make(map[string]bool, len(list.Data))
	for _, item := range list.Data {
		if item.ID == "" || item.Status == "" || seen[item.ID] {
			return report{}, errors.New("Agent37 inventory has an incomplete or duplicate instance")
		}
		seen[item.ID] = true
		if item.Status == "running" {
			r.Running++
		}
	}
	return r, nil
}

// Only emit complete windows. Absent measurements and explicit zero differ.
func (c client) usage(ctx context.Context, now time.Time, days int) ([]day, error) {
	start := now.AddDate(0, 0, -days)
	from, to := start.Format(time.DateOnly), now.AddDate(0, 0, -1).Format(time.DateOnly)
	var reply struct {
		From string `json:"from"`
		To   string `json:"to"`
		Days []struct {
			Date    string `json:"date"`
			Compute *int64 `json:"compute_micros"` //nolint:tagliatelle // Agent37 names the field in snake case.
			Awake   *int64 `json:"awake_minutes"`  //nolint:tagliatelle // Agent37 names the field in snake case.
		} `json:"days"`
	}
	if err := c.get(ctx, "usage?from="+from+"&to="+to, &reply); err != nil {
		return nil, err
	}
	if reply.From != from || reply.To != to || len(reply.Days) != days {
		return nil, errors.New("Agent37 usage window is incomplete")
	}
	result := make([]day, days)
	for i, d := range reply.Days {
		if d.Date != start.AddDate(0, 0, i).Format(time.DateOnly) || !validMeter(d.Compute) || !validMeter(d.Awake) {
			return nil, errors.New("Agent37 usage has a missing or invalid daily measurement")
		}
		result[i] = day{Date: d.Date, ComputeUSDMicros: *d.Compute, AwakeMinutes: *d.Awake}
	}
	return result, nil
}

func validMeter(v *int64) bool { return v != nil && *v >= 0 }

func (c client) get(ctx context.Context, path string, out any) (resultErr error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.agent37.com/v1/"+path, http.NoBody)
	if err != nil {
		return errors.New("invalid Agent37 request")
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "application/json")
	h := http.Client{
		Timeout:       15 * time.Second,
		Transport:     c.transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := h.Do(req)
	if err != nil {
		return fmt.Errorf("Agent37 %s request failed", req.URL.Path)
	}
	defer func() {
		if closeErr := res.Body.Close(); closeErr != nil && resultErr == nil {
			resultErr = errors.New("closing Agent37 response failed")
		}
	}()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("Agent37 %s returned HTTP %d", req.URL.Path, res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, responseLimit+1))
	if err != nil || len(data) > responseLimit || json.Unmarshal(data, out) != nil {
		return fmt.Errorf("Agent37 %s returned an invalid or oversized response", req.URL.Path)
	}
	return nil
}
