package prompty_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"

	p "github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/manifest"
	r "github.com/skosovsky/prompty/remoteregistry"
)

type auditFetcher struct {
	body          string
	calls, closed int
}

func (f *auditFetcher) Fetch(context.Context, string) ([]byte, error) {
	f.calls++
	return []byte(f.body), nil
}
func (f *auditFetcher) Close() error { f.closed++; return nil }

func TestAuditIndependent(t *testing.T) {
	// Arrange
	newCache := func(v string) (*r.CachedRegistry, *auditFetcher) {
		f := &auditFetcher{
			body: `{"id":"same","version":"` + v + `","messages":[{"role":"user","content":[{"type":"text","text":"Hello"}]}]}`,
		}
		base, e := r.New(f, r.WithParser(manifest.NewJSONParser()))
		if e != nil {
			t.Fatal(e)
		}
		return r.WithCacheLimit(base, 0, 1), f
	}
	first, f := newCache("1")
	second, g := newCache("2")
	t.Cleanup(func() {
		if err := second.Close(); err != nil {
			t.Error(err)
		}
	})
	digest := func(c *r.CachedRegistry) string {
		snap, e := c.CaptureManifest(t.Context(), "same")
		if e != nil {
			t.Fatal(e)
		}
		return snap.Descriptor().Digest
	}
	// Act
	one, two := digest(first), digest(second)
	first.EvictAll()
	if e := first.Close(); e != nil {
		t.Fatal(e)
	}
	next := digest(second)
	// Assert
	if one == two || next != two || f.closed != 1 || g.closed != 0 || g.calls != 1 {
		t.Fatal(one, two, next, f, g)
	}
}

func ExamplePromptRecipe_Checkpoint() {
	// The host chooses one logical ID before capturing its source.
	ctx := context.Background()
	f := &auditFetcher{
		body: `{"id":"same","version":"1","messages":[{"role":"user","content":[{"type":"text","text":"Hello"}]}]}`,
	}
	base, err := r.New(f, r.WithParser(manifest.NewJSONParser()))
	if err != nil {
		panic(err)
	}
	cache := r.WithCacheLimit(base, 0, 1)
	defer func() {
		if closeErr := cache.Close(); closeErr != nil {
			panic(closeErr)
		}
	}()
	desc, err := cache.RecommendManifestDescriptor(ctx, "same")
	if err != nil {
		panic(err)
	}
	recipe, err := p.NewPromptRecipe[struct{}, struct{}](desc, struct{}{})
	if err != nil {
		panic(err)
	}
	cp, err := recipe.Checkpoint()
	if err != nil {
		panic(err)
	}
	restored, err := p.PromptRecipeFromCheckpoint(cp)
	if err != nil {
		panic(err)
	}
	fmt.Println(restored.Descriptor.ID, restored.Descriptor.Digest == desc.Digest, restored.Verify(ctx, cache) == nil)
	f.body = `{"id":"same","version":"1","messages":[{"role":"user","content":[{"type":"text","text":"Changed"}]}]}`
	cache.Evict("same")
	fmt.Println(errors.Is(restored.Verify(ctx, cache), p.ErrManifestDigestMismatch))
	// Output:
	// same true true
	// true
}

type accessKey struct{}

type drainingFetcher struct {
	auditFetcher

	release chan struct{}
	leaked  bool
}

func (f *drainingFetcher) Fetch(ctx context.Context, id string) ([]byte, error) {
	f.leaked = ctx.Value(accessKey{}) != nil
	<-f.release
	return f.auditFetcher.Fetch(ctx, id)
}

func TestHostWaitsForRegistryCapture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange. Permissions belong to the instance, even for the first waiter.
		f := &drainingFetcher{release: make(chan struct{})}
		f.body = `{"id":"same","version":"1","messages":[{"role":"user","content":[{"type":"text","text":"Hello"}]}]}`
		base, err := r.New(f, r.WithParser(manifest.NewJSONParser()))
		if err != nil {
			t.Fatal(err)
		}
		cache := r.WithCacheLimit(base, 0, 1)
		ctx := context.WithValue(t.Context(), accessKey{}, "reader")
		done := make(chan error, 1)
		// Act. The host joins the outstanding capture before closing the base.
		go func() {
			_, captureErr := cache.CaptureManifest(ctx, "same")
			done <- errors.Join(captureErr, cache.Close())
		}()
		synctest.Wait()
		early := f.closed
		close(f.release)
		err = <-done
		// Assert.
		if err != nil || early != 0 || f.closed != 1 || f.leaked || f.calls != 1 {
			t.Fatalf(
				"capture %v, early %d, closed %d, inherited %t, fetches %d",
				err,
				early,
				f.closed,
				f.leaked,
				f.calls,
			)
		}
	})
}
