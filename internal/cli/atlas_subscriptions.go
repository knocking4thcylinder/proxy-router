//go:build windows || (cgo && (darwin || linux))

package cli

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

// Only expose the display fields needed by Atlas. Even legacy LastError
// values can contain a full subscription link.
type atlasSubscription struct {
	Name, Updated, Usage, Expires, Warning string
	Servers                                int
	Failed, Limited                        bool
	Fraction                               float64
}

func atlasSubscriptions(state *config.State, defaultRoute string, rules []atlasRule) []atlasSubscription {
	items := make([]atlasSubscription, 0, len(state.Subscriptions))
	affected := map[string]int{}
	for _, rule := range rules {
		if rule.Server != "" && !rule.Direct && !rule.Blocked {
			affected[rule.Group]++
		}
	}
	cur, selected := state.Current()
	for _, sub := range state.Subscriptions {
		item := atlasSubscription{Name: sub.Name, Servers: len(sub.Servers), Updated: ago(sub.UpdatedAt), Failed: sub.LastError != ""}
		info := sub.Info
		used := info.Upload + info.Download
		if info.Total > 0 {
			item.Limited = true
			item.Usage = humanBytes(used) + " of " + humanBytes(info.Total)
			item.Fraction = max(0, min(1, float64(used)/float64(info.Total)))
		} else if used > 0 {
			item.Usage = humanBytes(used) + " used"
		}
		if !info.Expire.IsZero() {
			item.Expires = info.Expire.Local().Format("Jan 2, 2006")
		}
		var warnings []string
		if selected && cur.Group == sub.Name && defaultRoute != "direct" {
			warnings = append(warnings, "This removes your default server. Choose another server to resume routing.")
		}
		if n := affected[sub.Name]; n == 1 {
			warnings = append(warnings, "1 app rule will be blocked until reassigned.")
		} else if n > 1 {
			warnings = append(warnings, fmt.Sprintf("%d app rules will be blocked until reassigned.", n))
		}
		item.Warning = strings.Join(warnings, " ")
		items = append(items, item)
	}
	return items
}

func (q atlasRequest) changeSubscription(dir string) error {
	e, err := loadFromDir(dir)
	if err != nil {
		return err
	}
	ctx := context.Background()
	switch q.Action {
	case "subAdd":
		raw := strings.TrimSpace(q.Value)
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" {
			return errors.New("Enter a valid HTTPS subscription URL")
		}
		name := strings.TrimSpace(q.Name)
		if name == config.ManualGroup || strings.Contains(name, "/") || clean(name) != name {
			return errors.New("Choose a single-line name without slashes. The name “manual” is reserved.")
		}
		for _, sub := range e.state.Subscriptions {
			if sub.URL == raw {
				return errors.New("This subscription is already in your list")
			}
			if name != "" && strings.EqualFold(name, sub.Name) {
				return errors.New("That name is already in use. Choose another name.")
			}
		}
		_, err = e.addSubscription(ctx, &config.Subscription{URL: raw}, name)
		return err
	case "subRemove":
		return e.removeSubscription(q.Name)
	case "subUpdate", "subUpdateAll":
		subs := e.state.Subscriptions
		if q.Action == "subUpdate" {
			sub := e.state.Subscription(q.Name)
			if sub == nil {
				return errors.New("This subscription is no longer in your list")
			}
			subs = []*config.Subscription{sub}
		}
		if len(subs) == 0 {
			return errors.New("Add a subscription first")
		}
		failed := e.updateAll(ctx, subs)
		if err := e.saveUpdated(subs); err != nil {
			return err
		}
		if failed > 0 {
			if len(subs) == 1 {
				return fmt.Errorf("Kept cached servers. %s", subs[0].LastError)
			}
			return fmt.Errorf("%d of %d updates failed. Kept cached servers for those subscriptions.", failed, len(subs))
		}
		return nil
	}
	return errors.New("Unknown subscription action")
}
