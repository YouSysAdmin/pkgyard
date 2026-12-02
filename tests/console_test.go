package tests

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The console's own rules, checked from here because they span files no Go package owns.
// Each walks web/src and names the file it refuses.

const webSrc = "../web/src"

func walkConsole(t *testing.T, ext string, fn func(path, content string)) {
	t.Helper()
	err := filepath.Walk(webSrc, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		if info.IsDir() || !strings.HasSuffix(path, ext) {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		fn(filepath.ToSlash(path), string(data))

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A piece of UI that exists as a component is written as that component. Hand-written copies drift,
// which is how three dialogs end up closing three different ways.
func TestTheConsoleUsesItsOwnComponents(t *testing.T) {
	rules := []struct {
		pattern   *regexp.Regexp
		component string
		owner     string
	}{
		{regexp.MustCompile(`class="page-header"`), "PageHeader", "components/PageHeader.vue"},
		{regexp.MustCompile(`class="modal-overlay"`), "BaseModal", "components/BaseModal.vue"},
		{regexp.MustCompile(`class="empty-state"`), "EmptyState", "components/EmptyState.vue"},
		{regexp.MustCompile(`class="loading-page"`), "LoadingBlock", "components/LoadingBlock.vue"},
		{regexp.MustCompile(`class="stat-card"`), "StatCard or a view's own stat block", "components/StatCard.vue"},
		{regexp.MustCompile(`class="toast-container"`), "ToastStack", "components/ToastStack.vue"},
	}

	walkConsole(t, ".vue", func(path, content string) {
		for _, r := range rules {
			if strings.HasSuffix(path, r.owner) {
				continue
			}

			// Run detail and the chart draw their own stat tiles with the stylesheet's classes,
			// which the StatCard rule allows.
			if r.component[:8] == "StatCard" && (strings.HasSuffix(path, "RunReport.vue")) {
				continue
			}

			if r.pattern.MatchString(content) {
				t.Errorf("%s writes %s by hand, use the %s component", path, r.pattern, r.component)
			}
		}
	})
}

var bareTemplate = regexp.MustCompile(`(?m)^[ \t]+<template>[ \t]*$`)

// One refresher. A setInterval in a view polls every open tab forever and skips none
// of the rules useAutoRefresh is written for.
func TestTheConsoleDoesOneThingOneWay(t *testing.T) {
	walkConsole(t, ".vue", func(path, content string) {
		if strings.Contains(content, "setInterval(") {
			t.Errorf("%s calls setInterval, use useAutoRefresh", path)
		}

		if strings.Contains(content, "'/app/login'") || strings.Contains(content, `"/app/login"`) {
			t.Errorf("%s names the login path, go through composables/session.ts", path)
		}

		// A click that navigates is a link the browser can open in a new tab: a router-link, or a row through
		// composables/rowLink.ts with a router-link in its title cell.
		// The template is where a click is handled: a push written there, on a click or on a child's event,
		// is a navigation no browser can open in a new tab. A push after an action lives in the script.
		if _, tpl, ok := strings.Cut(content, "\n<template>"); ok && strings.Contains(tpl, "router.push(") {
			t.Errorf("%s navigates from its template, use a router-link or useRowLink so it opens in a new tab", path)
		}

		// A nested <template> without a directive is the HTML element, whose content never renders.
		if bareTemplate.MatchString(content) {
			t.Errorf("%s has a nested <template> without v-if, v-for or a slot, its content is not shown", path)
		}
	})
	walkConsole(t, ".ts", func(path, content string) {
		if strings.HasSuffix(path, "composables/useAutoRefresh.ts") {
			return
		}

		if strings.Contains(content, "setInterval(") {
			t.Errorf("%s calls setInterval, use useAutoRefresh", path)
		}

		if !strings.HasSuffix(path, "composables/session.ts") && strings.Contains(content, "/app/login") {
			t.Errorf("%s names the login path, go through composables/session.ts", path)
		}
	})
}

// Every nav entry's icon exists, and every glyph in the map is used by a nav entry or a layout.
// A typo renders a blank gap and reports nothing.
func TestEveryNavIconExists(t *testing.T) {
	icons := readFile(t, "layouts/icons.ts")
	nav := readFile(t, "layouts/navigation.ts")

	defined := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s+'([a-z0-9-]+)': '<svg`).FindAllStringSubmatch(icons, -1) {
		defined[m[1]] = true
	}

	if len(defined) == 0 {
		t.Fatal("no icons parsed from icons.ts")
	}

	for _, m := range regexp.MustCompile(`icon: '([a-z0-9-]+)'`).FindAllStringSubmatch(nav, -1) {
		if !defined[m[1]] {
			t.Errorf("navigation uses icon %q, which icons.ts does not define", m[1])
		}
	}

	// Each glyph used somewhere, through getIcon('name') or a nav entry.
	var used = map[string]bool{}
	for _, m := range regexp.MustCompile(`icon: '([a-z0-9-]+)'`).FindAllStringSubmatch(nav, -1) {
		used[m[1]] = true
	}

	walkConsole(t, ".vue", func(_, content string) {
		for _, m := range regexp.MustCompile(`getIcon\('([a-z0-9-]+)'\)`).FindAllStringSubmatch(content, -1) {
			used[m[1]] = true
		}

		for _, m := range regexp.MustCompile(`getIcon\(collapsed \? '([a-z0-9-]+)' : '([a-z0-9-]+)'\)`).FindAllStringSubmatch(content, -1) {
			used[m[1]], used[m[2]] = true, true
		}
	})

	for name := range defined {
		if !used[name] {
			t.Errorf("icons.ts defines %q, which nothing renders", name)
		}
	}
}

// Every route's component file exists, so a mistyped import fails here rather than as a blank page at click time.
func TestEveryRouteComponentExists(t *testing.T) {
	router := readFile(t, "router/index.ts")
	for _, m := range regexp.MustCompile(`import\('\.\./(views/[^']+)'\)`).FindAllStringSubmatch(router, -1) {
		if _, err := os.Stat(filepath.Join(webSrc, m[1])); err != nil {
			t.Errorf("router imports %s, which does not exist", m[1])
		}
	}

	// And every view is routed, or it is a part another view mounts.
	walkConsole(t, ".vue", func(path, _ string) {
		if !strings.Contains(path, "/views/") {
			return
		}

		_, rel, _ := strings.Cut(path, "/views/")
		rel = "views/" + rel
		if strings.Contains(router, "'../"+rel+"'") {
			return
		}

		// Parts are imported by a sibling view.
		base := filepath.Base(rel)
		found := false
		walkConsole(t, ".vue", func(other, content string) {
			if other != path && strings.Contains(content, "/"+base+"'") {
				found = true
			}
		})
		if !found {
			t.Errorf("%s is neither routed nor mounted by another view", rel)
		}
	})
}

// A status scope named in a template exists in statusBadge.ts.
func TestEveryStatusScopeExists(t *testing.T) {
	src := readFile(t, "composables/statusBadge.ts")
	defined := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s+(\w+): \{`).FindAllStringSubmatch(src, -1) {
		defined[m[1]] = true
	}

	walkConsole(t, ".vue", func(path, content string) {
		for _, m := range regexp.MustCompile(`scope="(\w+)"`).FindAllStringSubmatch(content, -1) {
			if !defined[m[1]] {
				t.Errorf("%s uses status scope %q, which statusBadge.ts does not define", path, m[1])
			}
		}
	})
}

func readFile(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(webSrc, rel))
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}
