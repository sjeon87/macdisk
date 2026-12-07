//go:build !darwin

package apps

import "context"

func defaultReadAppGroups(context.Context, string) ([]string, error) {
	return nil, nil
}
