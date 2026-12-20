// Package dispatch binds a prompty tool batch to one authorized toolsy view.
package dispatch

import (
	"context"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/skosovsky/toolsy"

	"github.com/skosovsky/prompty"
)

var (
	ErrAccess     = errors.New("dispatch: view or access changed")
	ErrIdentity   = errors.New("dispatch: invalid call or host identity")
	ErrIncomplete = errors.New("dispatch: incomplete exchange")
	ErrProjection = errors.New("dispatch: unsupported model result")
	ErrUnknown    = errors.New("dispatch: unknown execution outcome")
)

// Grant is supplied independently by the host at every authority boundary.
type Grant struct {
	ViewID string
	Names  []string
}

// Config holds host policy for a single session. Access is mandatory.
// Validator, if present, must be pure. Activity replaces local execution.
type Config struct {
	// CallContext supplies fresh, trusted subject and scope per action.
	CallContext func(context.Context, Identity) (toolsy.CallContext, error)
	// Record receives the full private outcome, even on failure or cancellation.
	// It must not mutate its inputs. Returning an error stops the batch.
	Record      func(context.Context, Identity, toolsy.ToolOutcome, error) error
	ForcedTool  string
	Access      func(context.Context) (Grant, error)
	Destination prompty.ProfileIdentity
	Validator   prompty.ToolValidator
	Activity    func(context.Context, Action) (toolsy.ToolOutcome, error)
	Projection  Projection
}

// Bridge owns a session created from exactly the advertised view.
type Bridge struct {
	config      Config
	view        *toolsy.RegistryView
	session     *toolsy.Session
	manifests   map[string]manifest
	definitions []prompty.ToolDefinition
}

func canceled(ctx context.Context) error {
	if ctx == nil {
		return context.Canceled
	}
	return errors.Join(ctx.Err(), context.Cause(ctx))
}

func validID(s string) bool {
	return utf8.ValidString(s) && s != "" && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

// New checks a host grant before reading the view's declarations.
func New(ctx context.Context, view *toolsy.RegistryView, config Config) (*Bridge, error) {
	d := config.Destination
	var profile prompty.CapabilityProfile
	profile.Identity, profile.Provenance = d, "host"
	if !validID(d.Provider) || !validID(d.Model) || prompty.ValidateCapabilityProfile(profile) != nil {
		return nil, prompty.ErrStateDestination
	}
	b := new(Bridge)
	b.view, b.config = view, config
	if err := b.authorize(ctx); err != nil {
		return nil, err
	}
	set, err := view.ManifestSet()
	if err = errors.Join(err, canceled(ctx)); err != nil {
		return nil, err
	}
	manifests, err := snapshot(view, set)
	if err = errors.Join(err, canceled(ctx)); err != nil {
		return nil, err
	}
	b.manifests = manifests
	defs, err := definitions(view.ToolNames(), manifests)
	if err = errors.Join(err, canceled(ctx)); err != nil {
		return nil, err
	}
	b.definitions = defs
	if config.ForcedTool != "" && !slices.Contains(view.ToolNames(), config.ForcedTool) {
		return nil, ErrAccess
	}
	var policy toolsy.RunPolicy
	policy.ForcedTool = config.ForcedTool
	b.session, err = view.NewSession(toolsy.WithRunPolicy(policy))
	if err = errors.Join(err, canceled(ctx)); err != nil {
		return nil, err
	}
	if err = b.check(ctx); err != nil {
		return nil, err
	}
	return b, nil
}

func (b *Bridge) authorize(ctx context.Context) error {
	if err := canceled(ctx); err != nil {
		return err
	}
	if b == nil || b.view == nil || b.config.Access == nil {
		return errors.Join(ErrAccess, canceled(ctx))
	}
	grant, err := b.config.Access(ctx)
	if err != nil {
		return errors.Join(ErrAccess, err, canceled(ctx))
	}
	snap := b.view.Snapshot()
	names := slices.Clone(grant.Names)
	slices.Sort(names)
	if grant.ViewID == "" || grant.ViewID != snap.ID || len(names) == 0 ||
		!slices.Equal(names, snap.ToolNames) || !slices.Equal(names, b.view.ToolNames()) {
		return errors.Join(ErrAccess, canceled(ctx))
	}
	return canceled(ctx)
}

func (b *Bridge) check(ctx context.Context) error {
	if err := b.authorize(ctx); err != nil {
		return err
	}
	set, err := b.view.ManifestSet()
	if err != nil || b.session == nil {
		return errors.Join(ErrAccess, err, canceled(ctx))
	}
	if err = canceled(ctx); err != nil {
		return err
	}
	current, err := snapshot(b.view, set)
	if err != nil || !maps.Equal(current, b.manifests) {
		return errors.Join(ErrAccess, err, canceled(ctx))
	}
	binding := b.session.Binding()
	if binding.View.ID != b.view.Snapshot().ID || binding.ManifestDigest != binding.View.ManifestDigest {
		return errors.Join(ErrAccess, canceled(ctx))
	}
	return canceled(ctx)
}

type manifest struct {
	wire       string
	completion toolsy.CompletionPolicy
}

// Compare the complete JSON representation. Host fields excluded from JSON
// (including functions) have no role in the view's manifest contract.
func snapshot(view *toolsy.RegistryView, set toolsy.ManifestSet) (map[string]manifest, error) {
	names := set.Names()
	if !slices.Equal(names, view.ToolNames()) {
		return nil, ErrAccess
	}
	result := make(map[string]manifest, len(names))
	for _, name := range names {
		m, ok := set.Manifest(name)
		if !ok || !validID(name) || m.Name != name || m.Parameters == nil {
			return nil, ErrAccess
		}
		raw, err := json.Marshal(
			m,
			jsonv1.DefaultOptionsV1(),
			jsontext.AllowInvalidUTF8(false),
			jsontext.AllowDuplicateNames(false),
		)
		if err != nil {
			return nil, errors.Join(ErrAccess, err)
		}
		result[name] = manifest{wire: string(raw), completion: m.CompletionPolicy}
	}
	return result, nil
}

func definitions(names []string, manifests map[string]manifest) ([]prompty.ToolDefinition, error) {
	defs := make([]prompty.ToolDefinition, 0, len(names))
	for _, name := range names {
		var m struct {
			Description string
			Parameters  jsontext.Value
		}
		if err := json.Unmarshal([]byte(manifests[name].wire), &m); err != nil {
			return nil, errors.Join(ErrAccess, err)
		}
		raw := m.Parameters
		dialect := ""
		fields, err := prompty.JSONDocumentAsMap(raw)
		if err != nil {
			return nil, errors.Join(ErrAccess, err)
		}
		if value, has := fields["$schema"]; has {
			var ok bool
			dialect, ok = value.(string)
			if !ok || !validID(dialect) {
				return nil, ErrAccess
			}
		}
		defs = append(
			defs,
			prompty.ToolDefinition{
				Name:         name,
				Description:  m.Description,
				Dialect:      dialect,
				Parameters:   raw,
				Capabilities: nil,
			},
		)
	}
	return defs, nil
}

// Request populates a cloned prompt without widening any pre-existing scope.
func (b *Bridge) Request(ctx context.Context, base *prompty.PromptExecution) (*prompty.PromptExecution, error) {
	if err := b.check(ctx); err != nil {
		return nil, err
	}
	if base == nil || len(base.Tools) != 0 {
		return nil, ErrAccess
	}
	work := base.Clone()
	if forced := b.config.ForcedTool; forced != "" {
		if work.ForcedTool != "" && work.ForcedTool != forced {
			return nil, ErrAccess
		}
		work.ForcedTool = forced
	}
	work.Tools = b.definitions
	if err := prompty.ValidateExecutionToolScope(work); err != nil {
		return nil, err
	}
	var scope prompty.ToolScope
	if old := work.ToolScope(); old != nil {
		scope.Required = old.Required
	}
	for _, d := range work.Tools {
		scope.Allowed = append(scope.Allowed, prompty.ToolManifestFromDefinition(d))
	}
	scoped, err := work.WithToolScope(scope)
	if err != nil {
		return nil, err
	}
	if err = b.match(scoped); err != nil {
		return nil, err
	}
	if _, err = prompty.PrepareToolAdmission(ctx, scoped); err != nil {
		return nil, err
	}
	if err = b.check(ctx); err != nil {
		return nil, err
	}
	return scoped, nil
}

func (b *Bridge) match(e *prompty.PromptExecution) error {
	if e == nil || e.ToolScope() == nil || !reflect.DeepEqual(e.Tools, b.definitions) {
		return ErrAccess
	}
	if forced := b.config.ForcedTool; forced != "" && e.ForcedTool != forced {
		return ErrAccess
	}
	scope := e.ToolScope()
	if len(scope.Allowed) != len(b.definitions) {
		return ErrAccess
	}
	for i, d := range b.definitions {
		if !reflect.DeepEqual(scope.Allowed[i], prompty.ToolManifestFromDefinition(d)) {
			return ErrAccess
		}
	}
	d := b.config.Destination
	if (e.ModelOptions != nil && e.ModelOptions.Model != "" && e.ModelOptions.Model != d.Model) ||
		(e.Requirements.Override != nil && e.Requirements.Override.Identity != d) {
		return prompty.ErrStateDestination
	}
	return prompty.ValidateContinuation(e.Messages, d, time.Now())
}
