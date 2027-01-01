package login

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/clientcmd"
)

// projectFixture is contextFixture with a cluster that lists the projects
// nu-web and nu-default, in that order, and a store for each context.
func projectFixture(t *testing.T) (clientcmd.ConfigAccess, func(string) (previousStore, error), projectLister) {
	t.Helper()
	access, _ := contextFixture(t)
	dir := t.TempDir()
	storeFor := func(context string) (previousStore, error) {
		return previousStore{path: filepath.Join(dir, base64.RawURLEncoding.EncodeToString([]byte(context)))}, nil
	}
	return access, storeFor, projectsOf("nu-web", "nu-default")
}

// projectsOf lists the names as Namespaces.
func projectsOf(names ...string) projectLister {
	return func(context.Context) (*unstructured.UnstructuredList, error) {
		list := &unstructured.UnstructuredList{}
		list.SetAPIVersion("v1")
		list.SetKind("NamespaceList")
		for _, name := range names {
			u := unstructured.Unstructured{}
			u.SetAPIVersion("v1")
			u.SetKind("Namespace")
			u.SetName(name)
			list.Items = append(list.Items, u)
		}
		return list, nil
	}
}

func projectOf(t *testing.T, access clientcmd.ConfigAccess, context string) string {
	t.Helper()
	cfg, err := access.GetStartingConfig()
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Contexts[context].Namespace
}

func TestSwitchProjectAndBack(t *testing.T) {
	access, storeFor, list := projectFixture(t)
	where := func(project string) string {
		return "Account: nu\nTenant:  none\nProject: " + project + "\n"
	}
	for _, step := range []struct {
		target, want, out string
	}{
		{"nu-web", "nu-web", where("nu-web")},
		{"-", "nu-default", where("nu-default")},
		{"-", "nu-web", where("nu-web")},
		// Nothing changes, so "-" still leads back to nu-default.
		{"nu-web", "nu-web", "Already in project nu-web\n"},
		{"-", "nu-default", where("nu-default")},
	} {
		var out bytes.Buffer
		if err := switchProject(context.Background(), &out, access, "", storeFor, list, step.target, nil, ""); err != nil {
			t.Fatalf("switch to %q: %v", step.target, err)
		}
		if got := projectOf(t, access, "nu"); got != step.want {
			t.Fatalf("after %q the project is %q, want %q", step.target, got, step.want)
		}
		if out.String() != step.out {
			t.Errorf("after %q the output is %q, want %q", step.target, out.String(), step.out)
		}
	}
	if got := currentContext(t, access); got != "nu" {
		t.Errorf("the context is %q, want it unchanged", got)
	}
}

// The list marks the current project and names each one's tenant.
func TestListProjects(t *testing.T) {
	list := func(context.Context) (*unstructured.UnstructuredList, error) {
		l, _ := projectsOf("acme-web", "acme-default")(context.Background())
		for i := range l.Items {
			l.Items[i].SetLabels(map[string]string{tenantLabel: "acme"})
		}
		return l, nil
	}
	var out bytes.Buffer
	if err := listProjects(context.Background(), &out, list, "acme-web"); err != nil {
		t.Fatal(err)
	}
	want := "CURRENT   PROJECT        TENANT\n          acme-default   acme\n*         acme-web       acme\n"
	if out.String() != want {
		t.Errorf("list =\n%s\nwant\n%s", out.String(), want)
	}
	if err := listProjects(context.Background(), &out, projectsOf(), ""); err == nil || !strings.Contains(err.Error(), "you have no project") {
		t.Errorf("list without projects: %v", err)
	}
}

// --account switches that account's project and remembers its own previous
// one, and the current account stays as it is.
func TestSwitchProjectOfAnotherContext(t *testing.T) {
	access, storeFor, _ := projectFixture(t)
	list := projectsOf("customer-default", "customer-web")
	var out bytes.Buffer
	if err := switchProject(context.Background(), &out, access, "customer", storeFor, list, "customer-web", nil, ""); err != nil {
		t.Fatal(err)
	}
	if want := "Account: customer\nTenant:  none\nProject: customer-web\n"; out.String() != want {
		t.Errorf("the output is %q, want %q", out.String(), want)
	}
	if got := projectOf(t, access, "customer"); got != "customer-web" {
		t.Errorf("the project of customer is %q, want customer-web", got)
	}
	if got := projectOf(t, access, "nu"); got != "nu-default" {
		t.Errorf("the project of nu is %q, want it unchanged", got)
	}
	err := switchProject(context.Background(), &bytes.Buffer{}, access, "", storeFor, list, "-", nil, "")
	if err == nil || !strings.Contains(err.Error(), "remembers no previous project") {
		t.Errorf("nu project - in the context nu: error = %v, want none remembered", err)
	}
}

func TestSwitchProjectRefuses(t *testing.T) {
	forbidden := func(context.Context) (*unstructured.UnstructuredList, error) {
		return nil, errors.New("namespaces is forbidden")
	}
	for _, tc := range []struct {
		name, context, target string
		list                  projectLister
		want                  string
	}{
		{"an unknown name", "", "nope", nil, `you have no project "nope": your projects are nu-default, nu-web`},
		{"back with nothing remembered", "", "-", nil, "remembers no previous project"},
		{"no name and nobody to ask", "", "", nil, "name the project to switch to: nu-default, nu-web"},
		{"a context of another cluster", "kind", "nu-web", nil, `context "kind" does not sign in through the platform`},
		{"an unknown context", "nope", "nu-web", nil, `the kubeconfig has no context "nope"`},
		{"a cluster that lists no project", "", "nu-web", projectsOf(), "you have no project"},
		{"a cluster that refuses the list", "", "nu-web", forbidden, "namespaces is forbidden"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			access, storeFor, list := projectFixture(t)
			if tc.list != nil {
				list = tc.list
			}
			err := switchProject(context.Background(), &bytes.Buffer{}, access, tc.context, storeFor, list, tc.target, nil, "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to contain %q", err, tc.want)
			}
			if got := projectOf(t, access, "nu"); got != "nu-default" {
				t.Errorf("the project is %q, want it unchanged", got)
			}
		})
	}
}

func TestSwitchProjectAsks(t *testing.T) {
	access, storeFor, list := projectFixture(t)
	ask := func(names []string, current int) (string, error) {
		if strings.Join(names, ",") != "nu-default,nu-web" || current != 0 {
			t.Errorf("asked with %v and current %d, want the projects with nu-default as the current one", names, current)
		}
		return "nu-web", nil
	}
	if err := switchProject(context.Background(), &bytes.Buffer{}, access, "", storeFor, list, "", ask, ""); err != nil {
		t.Fatal(err)
	}
	if got := projectOf(t, access, "nu"); got != "nu-web" {
		t.Errorf("the project is %q, want nu-web", got)
	}

	// Leaving the picker changes nothing.
	var out bytes.Buffer
	none := func([]string, int) (string, error) { return "", nil }
	if err := switchProject(context.Background(), &out, access, "", storeFor, list, "", none, ""); err != nil {
		t.Fatal(err)
	}
	if got := projectOf(t, access, "nu"); got != "nu-web" || out.Len() != 0 {
		t.Errorf("the project is %q and the output %q, want nu-web and none", got, out.String())
	}
}

var namespacesResource = schema.GroupResource{Resource: "namespaces"}

func TestCreateProject(t *testing.T) {
	var created string
	var out bytes.Buffer
	create := func(_ context.Context, name string) error { created = name; return nil }
	// The cluster lists the project on its second look.
	looks := 0
	list := func(ctx context.Context) (*unstructured.UnstructuredList, error) {
		looks++
		if looks < 2 {
			return projectsOf("nu-default")(ctx)
		}
		return projectsOf("nu-default", "nu-web")(ctx)
	}
	if err := createProject(context.Background(), &out, "nu-web", create, list, time.Minute, "nu project nu-web"); err != nil {
		t.Fatal(err)
	}
	if created != "nu-web" || looks != 2 {
		t.Errorf("created %q after %d looks, want nu-web and 2", created, looks)
	}
	if want := "Created project nu-web\nWork in it with:\nnu project nu-web\n"; out.String() != want {
		t.Errorf("the output is %q, want %q", out.String(), want)
	}

	// A cluster that does not list it in time.
	out.Reset()
	if err := createProject(context.Background(), &out, "nu-web", create, projectsOf("nu-default"), 0, "nu project nu-web"); err != nil {
		t.Fatal(err)
	}
	if want := "Created project nu-web\nThe platform does not list it yet. In a moment, work in it with:\nnu project nu-web\n"; out.String() != want {
		t.Errorf("the output is %q, want %q", out.String(), want)
	}

	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"a name that exists", apierrors.NewAlreadyExists(namespacesResource, "nu-web"), "named nu-web exists already"},
		// The platform's admission says why, such as a name without the
		// tenant's prefix or a full quota.
		{"a name the platform refuses", apierrors.NewForbidden(namespacesResource, "x", errors.New("must start with 'nu-'")), "must start with 'nu-'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			create := func(context.Context, string) error { return tc.err }
			err := createProject(context.Background(), &bytes.Buffer{}, "nu-web", create, projectsOf(), 0, "nu project nu-web")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestSwitchAfterProjectDeletion(t *testing.T) {
	ctx := context.Background()
	defaultIs := func(project string) func(context.Context) (string, error) {
		return func(context.Context) (string, error) { return project, nil }
	}
	noDefault := defaultIs("")
	// The cluster lists nu-web, nu-default and nu-test; it still does
	// right after a delete, while the namespace terminates.
	list := projectsOf("nu-web", "nu-default", "nu-test")

	t.Run("another project", func(t *testing.T) {
		access, storeFor, _ := projectFixture(t)
		var out bytes.Buffer
		if err := switchAfterProjectDeletion(ctx, &out, access, "", "nu-web", storeFor, list, noDefault); err != nil {
			t.Fatal(err)
		}
		if out.Len() != 0 || projectOf(t, access, "nu") != "nu-default" {
			t.Errorf("said %q, project %q; want no switch from nu-default", out.String(), projectOf(t, access, "nu"))
		}
	})

	t.Run("the current one goes back to the previous", func(t *testing.T) {
		access, storeFor, _ := projectFixture(t)
		if err := switchProject(ctx, &bytes.Buffer{}, access, "", storeFor, list, "nu-test", nil, ""); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := switchAfterProjectDeletion(ctx, &out, access, "", "nu-test", storeFor, list, defaultIs("nu-web")); err != nil {
			t.Fatal(err)
		}
		if want := "Switched to project nu-default\n"; out.String() != want {
			t.Errorf("the output is %q, want %q", out.String(), want)
		}
		if got := projectOf(t, access, "nu"); got != "nu-default" {
			t.Errorf("the project is %q, want nu-default", got)
		}
		// "-" does not lead back to the deleted project.
		err := switchProject(ctx, &bytes.Buffer{}, access, "", storeFor, list, "-", nil, "")
		if err == nil || !strings.Contains(err.Error(), "remembers no previous project") {
			t.Errorf("nu project - after the delete: %v, want nothing remembered", err)
		}
	})

	t.Run("the current one without a previous goes to the default", func(t *testing.T) {
		access, storeFor, _ := projectFixture(t)
		var out bytes.Buffer
		if err := switchAfterProjectDeletion(ctx, &out, access, "", "nu-default", storeFor, list, defaultIs("nu-web")); err != nil {
			t.Fatal(err)
		}
		if want := "Switched to project nu-web\n"; out.String() != want {
			t.Errorf("the output is %q, want %q", out.String(), want)
		}
	})

	for name, fallback := range map[string]func(context.Context) (string, error){
		"no default":                          noDefault,
		"the default is the deleted one":      defaultIs("nu-default"),
		"a default the cluster does not list": defaultIs("nu-gone"),
		"the identity cannot be read": func(context.Context) (string, error) {
			return "", errors.New("unauthorized")
		},
	} {
		t.Run("the current one, and "+name, func(t *testing.T) {
			access, storeFor, _ := projectFixture(t)
			var out bytes.Buffer
			if err := switchAfterProjectDeletion(ctx, &out, access, "", "nu-default", storeFor, list, fallback); err != nil {
				t.Fatal(err)
			}
			if want := "Your commands still work in it. Choose another with:\nnu project\n"; out.String() != want {
				t.Errorf("the output is %q, want %q", out.String(), want)
			}
			if got := projectOf(t, access, "nu"); got != "nu-default" {
				t.Errorf("the project is %q, want it unchanged", got)
			}
		})
	}

	t.Run("the project of another context", func(t *testing.T) {
		access, storeFor, _ := projectFixture(t)
		var out bytes.Buffer
		customers := projectsOf("customer-default", "customer-web")
		if err := switchAfterProjectDeletion(ctx, &out, access, "customer", "customer-default", storeFor, customers, defaultIs("customer-web")); err != nil {
			t.Fatal(err)
		}
		if got := projectOf(t, access, "customer"); got != "customer-web" {
			t.Errorf("the project of customer is %q, want customer-web", got)
		}
		if got := projectOf(t, access, "nu"); got != "nu-default" {
			t.Errorf("the project of nu is %q, want it unchanged", got)
		}
	})

}
