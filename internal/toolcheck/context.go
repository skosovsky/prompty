// Package toolcheck validates host callbacks and preserves cancellation causes.
package toolcheck

import (
	"context"
	"errors"
	"reflect"
)

// Err returns nil until cancellation, then exposes both errors to [errors.Is].
func Err(ctx context.Context) error {
	err := ctx.Err()
	if err == nil {
		return nil
	}
	if cause := context.Cause(ctx); !errors.Is(err, cause) {
		return errors.Join(err, cause)
	}
	return err
}

// Missing detects absent callbacks, including typed nil interface values.
func Missing(port any) bool {
	if port == nil {
		return true
	}
	v := reflect.ValueOf(port)
	k := v.Kind()
	return (k == reflect.Pointer || k == reflect.Func || k == reflect.Map || k == reflect.Slice || k == reflect.Chan || k == reflect.Interface) &&
		v.IsNil()
}
