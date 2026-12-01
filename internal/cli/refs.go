package cli

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/yousysadmin/pkgyard/internal/apiclient"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/jsonnum"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// Every command takes what a person knows a thing by: a repository or a role by its name, an account by email.
// An id is taken as it is, so scripts keep working. A name that fits several is listed back rather than guessed.

// listAll reads every page of a list endpoint, the items under key.
func listAll[T any](ctx context.Context, c *apiclient.Client, path, key string) ([]T, error) {
	var all []T
	for {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}

		var page map[string]jsontext.Value
		if err := c.Do(ctx, "GET", path+sep+"limit=200&offset="+strconv.Itoa(len(all)), nil, &page); err != nil {
			return nil, err
		}

		var items []T
		if raw, ok := page[key]; ok {
			if err := jsonnum.Unmarshal(raw, &items); err != nil {
				return nil, err
			}
		}

		all = append(all, items...)

		var total int
		if raw, ok := page["total"]; !ok || jsonnum.Unmarshal(raw, &total) != nil || len(items) == 0 || len(all) >= total {
			return all, nil
		}
	}
}

// get calls the server and answers what its reply holds under key, decoded as c.Do decodes, the zero value when
// the key is absent.
func get[T any](ctx context.Context, c *apiclient.Client, method, path string, body any, key string) (T, error) {
	var v T
	var reply map[string]jsontext.Value
	if err := c.Do(ctx, method, path, body, &reply); err != nil {
		return v, err
	}

	if raw, ok := reply[key]; ok {
		if err := jsonnum.Unmarshal(raw, &v); err != nil {
			var zero T

			return zero, err
		}
	}

	return v, nil
}

// pickItem returns the one item that matches, or says why not: none, or several, listed with their ids.
func pickItem[T any](kind, ref string, items []T, id func(T) string, match func(T) bool, describe func(T) string) (T, error) {
	var hits []T
	for _, it := range items {
		if match(it) {
			hits = append(hits, it)
		}
	}

	var none T
	switch len(hits) {
	case 0:
		return none, fmt.Errorf("no %s is named %s", kind, ref)
	case 1:
		return hits[0], nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s names %d %ss, give the id:", ref, len(hits), kind)
	for _, h := range hits {
		fmt.Fprintf(&b, "\n  %s  %s", id(h), describe(h))
	}

	return none, errors.New(b.String())
}

// pick returns the id of the one item that matches, or says why not.
func pick[T any](kind, ref string, items []T, id func(T) string, match func(T) bool, describe func(T) string) (string, error) {
	it, err := pickItem(kind, ref, items, id, match, describe)
	if err != nil {
		return "", err
	}

	return id(it), nil
}

// byName resolves a reference to the id of the one item listed at path (key in the answer) whose name is ref, ids
// passing as they are: what most references are. fold compares names without case, as emails are.
func byName[T any](ctx context.Context, c *apiclient.Client, kind, path, key, ref string,
	id func(T) string, name func(T) string, fold bool,
) (string, error) {
	if ids.Valid(ref) {
		return ref, nil
	}

	list, err := listAll[T](ctx, c, path, key)
	if err != nil {
		return "", err
	}

	return pick(kind, ref, list, id, func(v T) bool {
		if fold {
			return strings.EqualFold(name(v), ref)
		}

		return name(v) == ref
	}, name)
}

func userRef(ctx context.Context, c *apiclient.Client, ref string) (string, error) {
	return byName(ctx, c, "account", "/api/v1/users", "users", ref,
		func(v *usermodel.User) string { return v.ID }, func(v *usermodel.User) string { return v.Email }, true)
}
