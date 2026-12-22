package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// PermissionEffect is the outcome of evaluating a permission request.
type PermissionEffect string

const (
	PermissionAllow PermissionEffect = "allow"
	PermissionAsk   PermissionEffect = "ask"
	PermissionDeny  PermissionEffect = "deny"
)

type PermissionRequest struct {
	Action string
	Target string
}

type Decision struct {
	Effect PermissionEffect
	Action string
	Target string
	Rule   string
	Scope  string
	Reason string
}

// PermissionEngineOptions overrides default rule file locations. Empty fields
// use the defaults resolved relative to the workspace / OS.
type PermissionEngineOptions struct {
	AdminSettingsPath   string
	GlobalSettingsPath  string
	ProjectSettingsPath string
	SharedSettingsPath  string
}

// PermissionEngine evaluates action(target) rules from admin_settings.json
// ceiling + Shared + Project + Global scopes with strict Deny > Ask > Allow
// precedence (PRD-SEC-001). Rules are reloaded on every Evaluate call so edits
// apply without re-initializing.
type PermissionEngine struct {
	workspace   string
	adminPath   string
	sharedPath  string
	projectPath string
	globalPath  string
}

type permissionRule struct {
	Action string
	Target string
	Effect PermissionEffect
	Scope  string
	Raw    string
}

type permissionsFile struct {
	Permissions *struct {
		Allow []string `json:"allow"`
		Ask   []string `json:"ask"`
		Deny  []string `json:"deny"`
	} `json:"permissions"`
}

var permissionActions = map[string]bool{
	"read_file": true, "write_file": true, "read_url": true,
	"execute_url": true, "download_url": true, "command": true, "mcp": true,
}

func NewPermissionEngine(workspaceRoot string, opts PermissionEngineOptions) (*PermissionEngine, error) {
	ws := strings.TrimSpace(workspaceRoot)
	if ws == "" {
		ws = "."
	}
	abs, err := filepath.Abs(ws)
	if err != nil {
		return nil, fmt.Errorf("permissions: resolve workspace: %w", err)
	}
	resolved := resolveSymlinksBestEffort(abs)

	adminPath := strings.TrimSpace(opts.AdminSettingsPath)
	if adminPath == "" {
		adminPath = defaultAdminSettingsPath()
	}
	globalPath := strings.TrimSpace(opts.GlobalSettingsPath)
	if globalPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("permissions: resolve home directory: %w", err)
		}
		globalPath = filepath.Join(home, ".gandhi-gravity", "config", "settings.json")
	}
	projectPath := strings.TrimSpace(opts.ProjectSettingsPath)
	if projectPath == "" {
		projectPath = filepath.Join(resolved, ".agents", "settings.json")
	}
	sharedPath := strings.TrimSpace(opts.SharedSettingsPath)
	if sharedPath == "" {
		sharedPath = filepath.Join(resolved, ".agents", "shared-settings.json")
	}
	return &PermissionEngine{
		workspace:   resolved,
		adminPath:   adminPath,
		sharedPath:  sharedPath,
		projectPath: projectPath,
		globalPath:  globalPath,
	}, nil
}

func defaultAdminSettingsPath() string {
	if runtime.GOOS == "windows" {
		if pd := os.Getenv("ProgramData"); pd != "" {
			return filepath.Join(pd, "GandhiGravity", "admin_settings.json")
		}
		return `C:\ProgramData\GandhiGravity\admin_settings.json`
	}
	return "/etc/gandhi-gravity/admin_settings.json"
}

// Evaluate returns the strictest matching decision across all scopes.
// Error means the request or rule configuration is invalid; callers must fail
// closed (treat as Deny).
func (e *PermissionEngine) Evaluate(req PermissionRequest) (Decision, error) {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if !permissionActions[action] {
		return Decision{}, fmt.Errorf("%w: unknown permission action %q", ErrInvalidInput, req.Action)
	}
	if strings.TrimSpace(req.Target) == "" {
		return Decision{}, fmt.Errorf("%w: target is required", ErrInvalidInput)
	}
	rules, err := e.loadRules()
	if err != nil {
		return Decision{}, err
	}
	filtered := make([]permissionRule, 0, len(rules))
	for _, r := range rules {
		if r.Action == action {
			filtered = append(filtered, r)
		}
	}
	target := strings.TrimSpace(req.Target)
	switch action {
	case "command":
		return e.evaluateCommand(action, req.Target, filtered)
	case "read_file", "write_file":
		return e.evaluateFile(action, target, filtered)
	case "read_url", "execute_url", "download_url":
		return e.evaluateURL(action, target, filtered)
	default:
		return evaluateSimple(action, target, filtered)
	}
}

func (e *PermissionEngine) loadRules() ([]permissionRule, error) {
	sources := []struct {
		name string
		path string
	}{
		{"admin", e.adminPath},
		{"shared", e.sharedPath},
		{"project", e.projectPath},
		{"global", e.globalPath},
	}
	var all []permissionRule
	for _, src := range sources {
		if strings.TrimSpace(src.path) == "" {
			continue
		}
		data, err := os.ReadFile(src.path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("permissions: read %s settings: %w", src.name, err)
		}
		var pf permissionsFile
		if err := json.Unmarshal(data, &pf); err != nil {
			return nil, fmt.Errorf("%w: %s settings: %v", ErrInvalidInput, src.name, err)
		}
		if pf.Permissions == nil {
			continue
		}
		lists := []struct {
			effect PermissionEffect
			raws   []string
		}{
			{PermissionDeny, pf.Permissions.Deny},
			{PermissionAsk, pf.Permissions.Ask},
			{PermissionAllow, pf.Permissions.Allow},
		}
		for _, list := range lists {
			for _, raw := range list.raws {
				r, err := parsePermissionRule(raw, list.effect, src.name)
				if err != nil {
					return nil, fmt.Errorf("%s settings: %w", src.name, err)
				}
				all = append(all, r)
			}
		}
	}
	return all, nil
}

func parsePermissionRule(raw string, effect PermissionEffect, scope string) (permissionRule, error) {
	trimmed := strings.TrimSpace(raw)
	open := strings.IndexByte(trimmed, '(')
	if open <= 0 || !strings.HasSuffix(trimmed, ")") {
		return permissionRule{}, fmt.Errorf("%w: malformed rule %q (want action(target))", ErrInvalidInput, raw)
	}
	action := strings.ToLower(strings.TrimSpace(trimmed[:open]))
	if !permissionActions[action] {
		return permissionRule{}, fmt.Errorf("%w: unknown rule action %q in %q", ErrInvalidInput, action, raw)
	}
	target := strings.TrimSpace(trimmed[open+1 : len(trimmed)-1])
	if target == "" || strings.ContainsRune(target, 0) || hasControlChars(target) {
		return permissionRule{}, fmt.Errorf("%w: invalid rule target in %q", ErrInvalidInput, raw)
	}
	switch action {
	case "command":
		if normalizeCommandForMatch(target) == "" {
			return permissionRule{}, fmt.Errorf("%w: empty command rule %q", ErrInvalidInput, raw)
		}
	case "read_url", "execute_url", "download_url":
		if target != "*" {
			if _, err := parseURLRule(target); err != nil {
				return permissionRule{}, fmt.Errorf("%w: invalid url rule %q: %v", ErrInvalidInput, raw, err)
			}
		}
	}
	return permissionRule{Action: action, Target: target, Effect: effect, Scope: scope, Raw: trimmed}, nil
}

func decisionFor(action, target string, effect PermissionEffect, rule *permissionRule) Decision {
	d := Decision{Effect: effect, Action: action, Target: target}
	if rule != nil {
		d.Rule = rule.Raw
		d.Scope = rule.Scope
	}
	switch effect {
	case PermissionDeny:
		d.Reason = "matched deny rule"
	case PermissionAsk:
		d.Reason = "matched ask rule"
	case PermissionAllow:
		d.Reason = "allowed by rule"
	}
	return d
}

func noMatchDecision(action, target string) Decision {
	return Decision{Effect: PermissionAsk, Action: action, Target: target, Reason: "no matching rule"}
}

// matchRules applies strict Deny > Ask > Allow precedence across all matching
// rules. Rules were loaded deny-before-ask-before-allow per scope, so the first
// highest-effect match wins deterministically.
func matchRules(rules []permissionRule, target string, match func(permissionRule, string) (bool, error)) (PermissionEffect, *permissionRule, error) {
	var deny, ask, allow *permissionRule
	for i := range rules {
		ok, err := match(rules[i], target)
		if err != nil {
			return "", nil, err
		}
		if !ok {
			continue
		}
		switch rules[i].Effect {
		case PermissionDeny:
			if deny == nil {
				r := rules[i]
				deny = &r
			}
		case PermissionAsk:
			if ask == nil {
				r := rules[i]
				ask = &r
			}
		case PermissionAllow:
			if allow == nil {
				r := rules[i]
				allow = &r
			}
		}
	}
	switch {
	case deny != nil:
		return PermissionDeny, deny, nil
	case ask != nil:
		return PermissionAsk, ask, nil
	case allow != nil:
		return PermissionAllow, allow, nil
	}
	return "", nil, nil
}

func evaluateSimple(action, target string, rules []permissionRule) (Decision, error) {
	eff, rule, err := matchRules(rules, target, func(r permissionRule, t string) (bool, error) {
		return wildcardMatch(strings.TrimSpace(r.Target), strings.TrimSpace(t)), nil
	})
	if err != nil {
		return Decision{}, err
	}
	if eff == "" {
		return noMatchDecision(action, target), nil
	}
	return decisionFor(action, target, eff, rule), nil
}

func (e *PermissionEngine) evaluateFile(action, target string, rules []permissionRule) (Decision, error) {
	canonical, err := e.canonicalFileTarget(target)
	if err != nil {
		return Decision{}, err
	}
	eff, rule, err := matchRules(rules, canonical, func(r permissionRule, canonicalTarget string) (bool, error) {
		if r.Target == "*" {
			return true, nil
		}
		pattern, err := e.canonicalFilePattern(r.Target)
		if err != nil {
			return false, err
		}
		return pathGlobMatch(pattern, canonicalTarget), nil
	})
	if err != nil {
		return Decision{}, err
	}
	if eff == "" {
		return noMatchDecision(action, target), nil
	}
	return decisionFor(action, target, eff, rule), nil
}

func (e *PermissionEngine) evaluateURL(action, target string, rules []permissionRule) (Decision, error) {
	tgt, err := parseURLTarget(target)
	if err != nil {
		return Decision{}, err
	}
	eff, rule, err := matchRules(rules, target, func(r permissionRule, rawTarget string) (bool, error) {
		if r.Target == "*" {
			return true, nil
		}
		pattern, err := parseURLRule(r.Target)
		if err != nil {
			return false, err
		}
		return pattern.matches(tgt), nil
	})
	if err != nil {
		return Decision{}, err
	}
	if eff == "" {
		return noMatchDecision(action, target), nil
	}
	return decisionFor(action, target, eff, rule), nil
}

func (e *PermissionEngine) evaluateCommand(action, target string, rules []permissionRule) (Decision, error) {
	analysis, err := analyzeShellCommand(target, 0)
	if err != nil {
		return Decision{}, err
	}
	rawNorm := normalizeCommandForMatch(target)

	// Deny any raw command or segment matching a deny rule.
	for i := range rules {
		if rules[i].Effect == PermissionDeny && wildcardMatch(normalizeCommandForMatch(rules[i].Target), rawNorm) {
			r := rules[i]
			return decisionFor(action, target, PermissionDeny, &r), nil
		}
	}
	var askRule, allowRule *permissionRule
	for i := range rules {
		if rules[i].Effect != PermissionAsk {
			continue
		}
		if wildcardMatch(normalizeCommandForMatch(rules[i].Target), rawNorm) {
			r := rules[i]
			askRule = &r
			break
		}
	}
	allAllowed := true
	sawDefaultAsk := false
	for _, seg := range analysis.Segments {
		var segDeny, segAsk, segAllow *permissionRule
		for i := range rules {
			r := rules[i]
			if !wildcardMatch(normalizeCommandForMatch(r.Target), seg) {
				continue
			}
			switch r.Effect {
			case PermissionDeny:
				if segDeny == nil {
					rr := r
					segDeny = &rr
				}
			case PermissionAsk:
				if segAsk == nil {
					rr := r
					segAsk = &rr
				}
			case PermissionAllow:
				if segAllow == nil {
					rr := r
					segAllow = &rr
				}
			}
		}
		if segDeny != nil {
			return decisionFor(action, target, PermissionDeny, segDeny), nil
		}
		if segAsk != nil {
			if askRule == nil {
				askRule = segAsk
			}
			allAllowed = false
			continue
		}
		if segAllow != nil {
			if allowRule == nil {
				allowRule = segAllow
			}
			continue
		}
		allAllowed = false
		sawDefaultAsk = true
	}

	if analysis.EnvHijack || analysis.HasRedirection || analysis.Opaque {
		var parts []string
		if analysis.EnvHijack {
			parts = append(parts, "environment override")
		}
		if analysis.HasRedirection {
			parts = append(parts, "shell redirection")
		}
		if analysis.Opaque {
			parts = append(parts, "uninspectable shell invocation")
		}
		return Decision{
			Effect: PermissionAsk,
			Action: action,
			Target: target,
			Reason: "shell hardening: " + strings.Join(parts, " and ") + " requires approval",
		}, nil
	}
	if askRule != nil {
		return decisionFor(action, target, PermissionAsk, askRule), nil
	}
	if allAllowed && !sawDefaultAsk && allowRule != nil {
		return decisionFor(action, target, PermissionAllow, allowRule), nil
	}
	return Decision{
		Effect: PermissionAsk,
		Action: action,
		Target: target,
		Reason: "no matching allow rule for command segment",
	}, nil
}

func resolveSymlinksBestEffort(p string) string {
	p = filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p
	}
	return filepath.Join(resolveSymlinksBestEffort(parent), filepath.Base(p))
}

func (e *PermissionEngine) canonicalFileTarget(target string) (string, error) {
	t := strings.TrimSpace(target)
	if t == "" || strings.ContainsRune(t, 0) {
		return "", fmt.Errorf("%w: invalid file target", ErrInvalidInput)
	}
	var joined string
	if filepath.IsAbs(t) {
		joined = t
	} else {
		joined = filepath.Join(e.workspace, t)
	}
	abs, err := filepath.Abs(joined)
	if err != nil {
		return "", fmt.Errorf("%w: invalid file target", ErrInvalidInput)
	}
	resolved := resolveSymlinksBestEffort(abs)
	return fileMatchPath(resolved), nil
}

func (e *PermissionEngine) canonicalFilePattern(pattern string) (string, error) {
	if pattern == "*" {
		return "*", nil
	}
	if strings.ContainsRune(pattern, 0) || hasControlChars(pattern) {
		return "", fmt.Errorf("%w: invalid file rule pattern", ErrInvalidInput)
	}
	var joined string
	if filepath.IsAbs(pattern) {
		joined = pattern
	} else {
		joined = filepath.Join(e.workspace, filepath.FromSlash(pattern))
	}
	return fileMatchPath(filepath.Clean(joined)), nil
}

func fileMatchPath(p string) string {
	s := filepath.ToSlash(p)
	if runtime.GOOS == "windows" {
		s = strings.ToLower(s)
	}
	return s
}

// --- URL rules -----------------------------------------------------------------

type urlRulePattern struct {
	bare        bool
	scheme      string
	host        string
	port        string
	pathPattern string
}

type urlTarget struct {
	scheme string
	host   string
	port   string
	path   string
	query  string
}

func defaultPort(scheme string) string {
	switch scheme {
	case "https":
		return "443"
	case "http":
		return "80"
	}
	return ""
}

func validPort(port string) bool {
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

func parseURLRule(raw string) (urlRulePattern, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || hasControlChars(raw) || strings.ContainsAny(raw, " \t") {
		return urlRulePattern{}, fmt.Errorf("%w: invalid url rule", ErrInvalidInput)
	}
	bare := !strings.Contains(raw, "://")
	parseInput := raw
	if bare {
		parseInput = "http://" + raw
	}
	u, err := url.Parse(parseInput)
	if err != nil {
		return urlRulePattern{}, fmt.Errorf("%w: invalid url rule", ErrInvalidInput)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return urlRulePattern{}, fmt.Errorf("%w: url rule scheme must be http or https", ErrInvalidInput)
	}
	if u.User != nil || u.Fragment != "" {
		return urlRulePattern{}, fmt.Errorf("%w: url rule cannot contain credentials or fragment", ErrInvalidInput)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return urlRulePattern{}, fmt.Errorf("%w: url rule host is required", ErrInvalidInput)
	}
	port := u.Port()
	if port != "" && !validPort(port) {
		return urlRulePattern{}, fmt.Errorf("%w: url rule port is invalid", ErrInvalidInput)
	}
	if !bare && port == "" {
		port = defaultPort(scheme)
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/*"
	}
	if u.RawQuery != "" {
		path = path + "?" + u.RawQuery
	}
	return urlRulePattern{bare: bare, scheme: scheme, host: host, port: port, pathPattern: path}, nil
}

func parseURLTarget(raw string) (urlTarget, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || hasControlChars(raw) || strings.ContainsAny(raw, " \t\r\n") {
		return urlTarget{}, fmt.Errorf("%w: invalid url target", ErrInvalidInput)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return urlTarget{}, fmt.Errorf("%w: invalid url target", ErrInvalidInput)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return urlTarget{}, fmt.Errorf("%w: url target scheme must be http or https", ErrInvalidInput)
	}
	if u.User != nil || u.Fragment != "" {
		return urlTarget{}, fmt.Errorf("%w: url target cannot contain credentials or fragment", ErrInvalidInput)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return urlTarget{}, fmt.Errorf("%w: url target host is required", ErrInvalidInput)
	}
	port := u.Port()
	if port == "" {
		port = defaultPort(scheme)
	} else if !validPort(port) {
		return urlTarget{}, fmt.Errorf("%w: url target port is invalid", ErrInvalidInput)
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	return urlTarget{scheme: scheme, host: host, port: port, path: path, query: u.RawQuery}, nil
}

func (p urlRulePattern) matches(t urlTarget) bool {
	if !p.bare && p.scheme != t.scheme {
		return false
	}
	if !wildcardMatch(p.host, t.host) {
		return false
	}
	if p.port != "" {
		if p.port != t.port {
			return false
		}
	} else if t.port != defaultPort(t.scheme) {
		// A rule omitting a port must not grant arbitrary localhost/custom ports.
		return false
	}
	matchPath := t.path
	if strings.Contains(p.pathPattern, "?") {
		matchPath = t.path + "?" + t.query
	}
	return wildcardMatch(p.pathPattern, matchPath)
}

// --- Wildcard matching ---------------------------------------------------------

type globToken struct {
	kind byte // 'l' literal, '?' single rune, '*' any sequence
	r    rune
}

func parseGlob(pattern string) []globToken {
	runes := []rune(pattern)
	tokens := make([]globToken, 0, len(runes))
	for i := 0; i < len(runes); i++ {
		switch runes[i] {
		case '\\':
			if i+1 < len(runes) {
				i++
				tokens = append(tokens, globToken{kind: 'l', r: runes[i]})
			} else {
				tokens = append(tokens, globToken{kind: 'l', r: '\\'})
			}
		case '*':
			// Collapse consecutive stars.
			if len(tokens) > 0 && tokens[len(tokens)-1].kind == '*' {
				continue
			}
			tokens = append(tokens, globToken{kind: '*'})
		case '?':
			tokens = append(tokens, globToken{kind: '?'})
		default:
			tokens = append(tokens, globToken{kind: 'l', r: runes[i]})
		}
	}
	return tokens
}

// wildcardMatch matches '*' (any sequence) and '?' (one rune) against s, with
// backslash escaping in the pattern.
func wildcardMatch(pattern, s string) bool {
	tokens := parseGlob(pattern)
	str := []rune(s)
	pi, si := 0, 0
	star := -1
	match := 0
	for si < len(str) {
		if pi < len(tokens) && (tokens[pi].kind == '?' || (tokens[pi].kind == 'l' && tokens[pi].r == str[si])) {
			pi++
			si++
			continue
		}
		if pi < len(tokens) && tokens[pi].kind == '*' {
			star = pi
			match = si
			pi++
			continue
		}
		if star >= 0 {
			pi = star + 1
			match++
			si = match
			continue
		}
		return false
	}
	for pi < len(tokens) && tokens[pi].kind == '*' {
		pi++
	}
	return pi == len(tokens)
}

// pathGlobMatch matches slash-separated paths where '*' and '?' do not cross
// '/' and '**' matches zero or more path segments.
func pathGlobMatch(pattern, target string) bool {
	pat := strings.Split(pattern, "/")
	tgt := strings.Split(target, "/")
	type key struct{ pi, ti int }
	memo := map[key]bool{}
	var rec func(pi, ti int) bool
	rec = func(pi, ti int) bool {
		k := key{pi, ti}
		if v, ok := memo[k]; ok {
			return v
		}
		var res bool
		switch {
		case pi == len(pat):
			res = ti == len(tgt)
		case pat[pi] == "**":
			if rec(pi+1, ti) {
				res = true
			} else if ti < len(tgt) && rec(pi, ti+1) {
				res = true
			}
		case ti == len(tgt):
			res = false
		default:
			res = wildcardMatch(pat[pi], tgt[ti]) && rec(pi+1, ti+1)
		}
		memo[k] = res
		return res
	}
	return rec(0, 0)
}
