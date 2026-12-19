//go:build windows || (cgo && (darwin || linux))

package cli

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

// Keep presentation metadata out of the service's strict route format.
// Group is already the subscription identity, so Section names a UI group.
type RuleLabel struct {
	Alias   string
	Section string
}

type ruleLabels map[string]RuleLabel

const labelsFile = "panel-rules.json"

func loadRuleLabels(dir string) (ruleLabels, error) {
	data, err := config.ReadUserFile(dir, labelsFile)
	if errors.Is(err, os.ErrNotExist) {
		return ruleLabels{}, nil
	}
	if err != nil {
		return nil, err
	}
	var labels ruleLabels
	if err = json.Unmarshal(data, &labels); err != nil || labels == nil {
		return nil, fmt.Errorf("Cannot read %s. Check the file before editing rules.", labelsFile)
	}
	return labels, nil
}

func (labels ruleLabels) revision(routes config.AppRoutes) string {
	rev := routes.Revision()
	if len(labels) == 0 {
		return rev
	}
	data, _ := json.Marshal(labels)
	return fmt.Sprintf("%s:%x", rev, sha256.Sum256(data))
}

func (labels ruleLabels) save(dir string) error {
	data, err := json.MarshalIndent(labels, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(filepath.Join(dir, labelsFile), data, 0600)
}

func (labels ruleLabels) set(key string, label RuleLabel) {
	if label == (RuleLabel{}) {
		delete(labels, key)
	} else {
		labels[key] = label
	}
}

func (q atlasRequest) changeRule(dir string) error {
	routes, err := config.LoadAppRoutes(dir)
	if err != nil {
		return err
	}
	labels, err := loadRuleLabels(dir)
	if err != nil {
		return err
	}
	if labels.revision(routes) != q.Revision {
		return errors.New("Rules changed. Reopen this rule and try again.")
	}
	q.Alias = strings.TrimSpace(q.Alias)
	q.Section = strings.TrimSpace(q.Section)
	for _, value := range []string{q.Alias, q.Section} {
		if utf8.RuneCountInString(value) > 80 || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return errors.New("Use a single line of up to 80 characters for names.")
		}
	}
	oldLabels := maps.Clone(labels)
	oldRoutes := maps.Clone(routes)
	if err = q.applyRule(routes, labels); err != nil {
		return err
	}
	maps.DeleteFunc(labels, func(k string, _ RuleLabel) bool { _, ok := routes[k]; return !ok })
	// A match replacement and a whole-group reassignment each result in
	// one atomic service-file write. Pure organization never touches it.
	if !maps.Equal(oldRoutes, routes) && q.Action != "delete" && !q.Direct {
		state, err := config.LoadState(dir)
		if err != nil {
			return err
		}
		target := config.AppRoute{Group: q.Group, Server: q.Name}
		if _, ok := target.Resolve(state.Entries()); !ok {
			return errors.New("Server missing or duplicated. Choose another destination.")
		}
	}
	changed := !maps.Equal(oldLabels, labels)
	if changed {
		if err = labels.save(dir); err != nil {
			return err
		}
	}
	if !maps.Equal(oldRoutes, routes) {
		if err = routes.Save(dir); err != nil && changed {
			return errors.Join(err, oldLabels.save(dir))
		}
	}
	return err
}

func (q atlasRequest) applyRule(routes config.AppRoutes, labels ruleLabels) error {
	target := appTarget{serverID{q.Group, q.Name}, q.Direct}
	if q.Direct {
		target.serverID = serverID{}
	}
	if (q.Action == "save" || q.Action == "sectionTarget") && !q.Direct && (q.Name == "" || q.Group == "") {
		return errors.New("Choose a destination")
	}
	switch q.Action {
	case "section", "sectionTarget":
		if q.PreviousSection == "" {
			return errors.New("Select a group")
		}
		found := false
		for key, r := range routes {
			label := labels[key]
			if label.Section != q.PreviousSection {
				if q.Action == "section" && q.Section != "" && label.Section == q.Section {
					return errors.New("A group with this name already exists")
				}
				continue
			}
			found = true
			if q.Action == "sectionTarget" {
				target.apply(&r)
				routes[key] = r
			} else {
				label.Section = q.Section
				labels.set(key, label)
			}
		}
		if !found {
			return errors.New("Group no longer exists")
		}
		return nil
	case "save", "delete":
	default:
		return errors.New("Unknown rule operation")
	}
	r, ok := routes[q.Key]
	if !ok && (q.Key != "" || q.Action == "delete") {
		return errors.New("Rule no longer exists")
	}
	if q.Action == "delete" {
		delete(routes, q.Key)
		return nil
	}
	edit := appRouteEdit{q.Key, r}
	if q.Kind != "" || q.Key == "" {
		var err error
		edit, err = q.draft()
		if err != nil {
			return err
		}
		if _, exists := routes[edit.name]; exists && edit.name != q.Key {
			return errors.New("This match already has a rule. Edit that rule instead.")
		}
	}
	target.apply(&edit.route)
	delete(routes, q.Key)
	routes[edit.name] = edit.route
	labels.set(edit.name, q.RuleLabel)
	return nil
}
