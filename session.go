package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

// globals are the persistent flags every command accepts.
var globals struct {
	json    bool
	profile string
	noInput bool
	noColor bool
}

func addGlobalFlags(cmd *cobra.Command) {
	flags := cmd.PersistentFlags()
	flags.BoolVar(&globals.json, "json", false, "print machine-readable JSON on stdout; errors go to stderr as JSON")
	flags.StringVar(&globals.profile, "profile", "", "use the [profiles.<name>] table from the config (env: SOLIDTIME_PROFILE)")
	flags.BoolVar(&globals.noInput, "no-input", false, "never prompt, even in a terminal")
	flags.BoolVar(&globals.noColor, "no-color", false, "disable colored output (also: NO_COLOR)")
}

// printJSON writes v to stdout as indented JSON. stdout carries nothing else in
// --json mode, so a caller can always pipe it straight into jq.
func printJSON(v any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(v)
}

// session bundles what every API-backed command needs: the effective config, a
// client and the organization. Lookups are cached for the life of the process,
// so a single command never fetches the same collection twice.
type session struct {
	client *Client
	org    string
	cfg    Config

	memberships    []Membership
	membership     *Membership
	cachedProjects []Project
	cachedTasks    []Task
	cachedTags     []Named
}

func newSession(timezone string) (*session, error) {
	cfg, err := loadConfig(configOptions{profile: globals.profile, timezone: timezone})
	if err != nil {
		return nil, err
	}
	if err := cfg.requireToken(); err != nil {
		return nil, err
	}
	s := &session{client: newClient(cfg.APIURL, cfg.Token), cfg: cfg, org: cfg.DefaultOrg}
	if s.org == "" {
		// Only an unconfigured org costs a lookup here; the memberships are
		// cached for anything that later needs your member id or role.
		if s.memberships, err = s.client.memberships(); err != nil {
			return nil, err
		}
		if s.org, err = resolveOrg(s.memberships, ""); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// myMembership is your membership in the selected organization: member id and role.
func (s *session) myMembership() (Membership, error) {
	if s.membership != nil {
		return *s.membership, nil
	}
	if s.memberships == nil {
		memberships, err := s.client.memberships()
		if err != nil {
			return Membership{}, err
		}
		s.memberships = memberships
	}
	membership, err := findMembership(s.memberships, s.org)
	if err != nil {
		return Membership{}, err
	}
	s.membership = &membership
	return membership, nil
}

// myMemberID is the id time entries belong to. It is per organization and not
// the same as your user id.
func (s *session) myMemberID() (string, error) {
	membership, err := s.myMembership()
	return membership.ID, err
}

// canViewAll reports whether your role may read everyone's time. Employees may
// only read their own, and an aggregate without member_id is refused for them.
func canViewAll(role string) bool {
	switch role {
	case "owner", "admin", "manager":
		return true
	}
	return false
}

func (s *session) allProjects() ([]Project, error) {
	if s.cachedProjects == nil {
		projects, err := s.client.projects(s.org)
		if err != nil {
			return nil, err
		}
		s.cachedProjects = projects
	}
	return s.cachedProjects, nil
}

func (s *session) allTasks() ([]Task, error) {
	if s.cachedTasks == nil {
		tasks, err := s.client.tasks(s.org)
		if err != nil {
			return nil, err
		}
		s.cachedTasks = tasks
	}
	return s.cachedTasks, nil
}

func (s *session) allTags() ([]Named, error) {
	if s.cachedTags == nil {
		tags, err := s.client.named(s.org, "tags")
		if err != nil {
			return nil, err
		}
		s.cachedTags = tags
	}
	return s.cachedTags, nil
}

// candidate is anything resolvable by id or name.
type candidate struct {
	ID   string
	Name string
}

// resolveName is the one matching rule for projects, tasks and tags:
//  1. exact id;
//  2. exact name, ignoring case;
//  3. a unique part of a name, ignoring case;
//
// and otherwise an error. An ambiguous match never picks one, because the
// choice decides what gets billed.
func resolveName(kind, needle string, items []candidate) (candidate, error) {
	needle = strings.TrimSpace(needle)
	if needle == "" {
		return candidate{}, usageErrorf("empty %s name", kind)
	}
	for _, item := range items {
		if strings.EqualFold(item.ID, needle) {
			return item, nil
		}
	}

	var exact, partial []candidate
	lower := strings.ToLower(needle)
	for _, item := range items {
		name := strings.ToLower(item.Name)
		if name == lower {
			exact = append(exact, item)
		} else if strings.Contains(name, lower) {
			partial = append(partial, item)
		}
	}

	matches := exact
	if len(matches) == 0 {
		matches = partial
	}
	switch len(matches) {
	case 0:
		return candidate{}, notFoundf("no %s matches %q", kind, needle)
	case 1:
		return matches[0], nil
	}

	names := make([]string, 0, len(matches))
	for i, match := range matches {
		if i == 10 {
			names = append(names, fmt.Sprintf("and %d more", len(matches)-10))
			break
		}
		names = append(names, fmt.Sprintf("%s (%s)", match.Name, match.ID))
	}
	return candidate{}, usageErrorf("%q matches %d %ss, be more specific or pass the id: %s",
		needle, len(matches), kind, strings.Join(names, ", "))
}

// findProject resolves a project by id or name. Archived projects match by id
// only unless includeArchived, so a new entry never lands on one by accident.
func (s *session) findProject(needle string, includeArchived bool) (Project, error) {
	projects, err := s.allProjects()
	if err != nil {
		return Project{}, err
	}
	var items []candidate
	byID := map[string]Project{}
	for _, project := range projects {
		byID[project.ID] = project
		if project.IsArchived && !includeArchived && !strings.EqualFold(project.ID, needle) {
			continue
		}
		items = append(items, candidate{ID: project.ID, Name: project.Name})
	}
	match, err := resolveName("project", needle, items)
	if err != nil {
		return Project{}, fmt.Errorf("%w (see 'solidtime projects')", err)
	}
	return byID[match.ID], nil
}

// findTask resolves a task by id or name, within projectID when it is set.
func (s *session) findTask(needle, projectID string) (Task, error) {
	tasks, err := s.allTasks()
	if err != nil {
		return Task{}, err
	}
	var items []candidate
	byID := map[string]Task{}
	for _, task := range tasks {
		if projectID != "" && task.ProjectID != projectID {
			continue
		}
		byID[task.ID] = task
		items = append(items, candidate{ID: task.ID, Name: task.Name})
	}
	match, err := resolveName("task", needle, items)
	if err != nil {
		return Task{}, err
	}
	return byID[match.ID], nil
}

// findTags resolves each tag by id or name and returns their ids.
func (s *session) findTags(needles []string) ([]string, error) {
	tags, err := s.allTags()
	if err != nil {
		return nil, err
	}
	items := make([]candidate, 0, len(tags))
	for _, tag := range tags {
		items = append(items, candidate{ID: tag.ID, Name: tag.Name})
	}
	ids := []string{}
	for _, needle := range needles {
		match, err := resolveName("tag", needle, items)
		if err != nil {
			return nil, err
		}
		ids = append(ids, match.ID)
	}
	return ids, nil
}

func (s *session) projectName(id *string) *string {
	if id == nil {
		return nil
	}
	if projects, err := s.allProjects(); err == nil {
		for _, project := range projects {
			if project.ID == *id {
				return &project.Name
			}
		}
	}
	return nil
}

func (s *session) taskName(id *string) *string {
	if id == nil {
		return nil
	}
	if tasks, err := s.allTasks(); err == nil {
		for _, task := range tasks {
			if task.ID == *id {
				return &task.Name
			}
		}
	}
	return nil
}
