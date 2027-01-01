package generic

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/cli-runtime/pkg/resource"
)

// fieldManager names the owner of the fields apply sets. It keeps the
// CLI's earlier name: the API server stores it on every applied resource,
// and a new name would conflict with the fields applied before.
const fieldManager = "airo"

// NewApplyCommand returns the apply command.
func NewApplyCommand(flags *genericclioptions.ConfigFlags, checkProject func(context.Context, *genericclioptions.ConfigFlags) error) *cobra.Command {
	var files []string
	cmd := &cobra.Command{
		Use:   "apply -f FILE",
		Short: "Create or update the resources in a file",
		Long: `Apply creates or updates the resources in YAML or JSON files, like
kubectl apply --server-side. A resource without a namespace goes to the
context's namespace.`,
		Example: `  nu apply -f agent.yaml
  nu apply -f manifests/         # every file in a directory
  cat agent.yaml | nu apply -f -`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ns, enforce, err := flags.ToRawKubeConfigLoader().Namespace()
			if err != nil {
				return err
			}
			r := resource.NewBuilder(newManifestClient(cmd.Context(), flags, checkProject)).
				Unstructured().
				NamespaceParam(ns).DefaultNamespace().
				FilenameParam(enforce, &resource.FilenameOptions{Filenames: files}).
				Flatten().
				Do()
			if err := r.Err(); err != nil {
				return err
			}
			return r.Visit(func(info *resource.Info, err error) error {
				if err != nil {
					return err
				}
				data, err := runtime.Encode(unstructured.UnstructuredJSONScheme, info.Object)
				if err != nil {
					return err
				}
				// Server-side apply: the API server merges, and refuses a
				// field that another tool owns with a different value.
				_, err = resource.NewHelper(info.Client, info.Mapping).
					WithFieldManager(fieldManager).
					Patch(info.Namespace, info.Name, types.ApplyPatchType, data, &metav1.PatchOptions{})
				if err != nil {
					return fmt.Errorf("%s: %w", info.ObjectName(), err)
				}
				name := info.Name
				if info.Namespace != "" {
					name = info.Namespace + "/" + name
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Applied %s %s\n", strings.ToLower(info.Mapping.GroupVersionKind.Kind), name)
				return nil
			})
		},
	}
	cmd.Flags().StringSliceVarP(&files, "file", "f", nil, "a file, a directory, a URL, or - for standard input")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}
