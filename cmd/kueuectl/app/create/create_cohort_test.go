/*
Copyright The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package create

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/spf13/cobra"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	apimachineryvalidation "k8s.io/apimachinery/pkg/api/validation"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/cli-runtime/pkg/genericiooptions"

	kueue "sigs.k8s.io/kueue/apis/kueue/v1beta2"
	"sigs.k8s.io/kueue/client-go/clientset/versioned/fake"
	cmdtesting "sigs.k8s.io/kueue/cmd/kueuectl/app/testing"
	utiltestingapi "sigs.k8s.io/kueue/pkg/util/testing/v1beta2"
)

func TestCreateCohort(t *testing.T) {
	testCases := map[string]struct {
		options  *CohortOptions
		expected *kueue.Cohort
	}{
		"success_create": {
			options: &CohortOptions{
				Name:       "cohort1",
				ParentName: "parent-cohort",
				FairSharing: &kueue.FairSharing{
					Weight: new(resource.MustParse("2")),
				},
				ResourceGroups: []kueue.ResourceGroup{
					{
						CoveredResources: []corev1.ResourceName{corev1.ResourceCPU, corev1.ResourceMemory},
						Flavors: []kueue.FlavorQuotas{
							*utiltestingapi.MakeFlavorQuotas("alpha").
								Resource(corev1.ResourceCPU, "4", "1", "2").
								Resource(corev1.ResourceMemory, "8Gi", "2Gi", "4Gi").
								Obj(),
						},
					},
				},
			},
			expected: &kueue.Cohort{
				APIVersion: "kueue.x-k8s.io/v1beta2",
				Kind:       "Cohort",
				Name:       "cohort1",
				Spec: kueue.CohortSpec{
					ParentName: "parent-cohort",
					FairSharing: &kueue.FairSharing{
						Weight: new(resource.MustParse("2")),
					},
					ResourceGroups: []kueue.ResourceGroup{
						{
							CoveredResources: []corev1.ResourceName{corev1.ResourceCPU, corev1.ResourceMemory},
							Flavors: []kueue.FlavorQuotas{
								*utiltestingapi.MakeFlavorQuotas("alpha").
									Resource(corev1.ResourceCPU, "4", "1", "2").
									Resource(corev1.ResourceMemory, "8Gi", "2Gi", "4Gi").
									Obj(),
							},
						},
					},
				},
			},
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			cohort := tc.options.createCohort()
			if diff := cmp.Diff(tc.expected, cohort); diff != "" {
				t.Errorf("Unexpected result (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestParseFairSharingWeight(t *testing.T) {
	testCases := map[string]struct {
		weight  string
		want    *kueue.FairSharing
		wantErr string
	}{
		"integer weight": {
			weight: "2",
			want: &kueue.FairSharing{
				Weight: new(resource.MustParse("2")),
			},
		},
		"zero weight": {
			weight: "0",
			want: &kueue.FairSharing{
				Weight: new(resource.MustParse("0")),
			},
		},
		"milli weight": {
			weight: "500m",
			want: &kueue.FairSharing{
				Weight: new(resource.MustParse("500m")),
			},
		},
		"minimum allowed positive weight": {
			weight: "2n",
			want: &kueue.FairSharing{
				Weight: new(resource.MustParse("2n")),
			},
		},
		"negative weight": {
			weight:  "-1",
			wantErr: fmt.Sprintf(`invalid fair sharing weight "-1" in --fair-sharing-weight: %s`, apimachineryvalidation.IsNegativeErrorMsg),
		},
		"collapsed positive weight": {
			weight:  "1n",
			wantErr: `invalid fair sharing weight "1n" in --fair-sharing-weight: when not 0, weight must be > 1n`,
		},
		"invalid quantity": {
			weight:  "abc",
			wantErr: fmt.Sprintf(`invalid fair sharing weight "abc" in --fair-sharing-weight: %s`, resource.ErrFormatWrong.Error()),
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			got, err := parseFairSharingWeight(tc.weight)
			var gotErr string
			if err != nil {
				gotErr = err.Error()
			}
			if diff := cmp.Diff(tc.wantErr, gotErr); diff != "" {
				t.Errorf("Unexpected error (-want/+got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("Unexpected FairSharing (-want/+got):\n%s", diff)
			}
		})
	}
}

func TestCreateCohortCmd(t *testing.T) {
	testCases := map[string]struct {
		args       []string
		wantOut    string
		wantErr    error
		wantCohort *kueue.Cohort
	}{
		"create minimal cohort": {
			args:    []string{"my-cohort"},
			wantOut: "cohort.kueue.x-k8s.io/my-cohort created\n",
			wantCohort: &kueue.Cohort{
				APIVersion: "kueue.x-k8s.io/v1beta2",
				Kind:       "Cohort",
				Name:       "my-cohort",
			},
		},
		"create cohort with all flags": {
			args: []string{
				"my-cohort",
				"--parent", "parent-cohort",
				"--fair-sharing-weight", "2",
				"--nominal-quota", "alpha:cpu=4;memory=8Gi",
				"--borrowing-limit", "alpha:cpu=1;memory=2Gi",
				"--lending-limit", "alpha:cpu=2;memory=4Gi",
			},
			wantOut: "cohort.kueue.x-k8s.io/my-cohort created\n",
			wantCohort: &kueue.Cohort{
				APIVersion: "kueue.x-k8s.io/v1beta2",
				Kind:       "Cohort",
				Name:       "my-cohort",
				Spec: kueue.CohortSpec{
					ParentName: "parent-cohort",
					FairSharing: &kueue.FairSharing{
						Weight: new(resource.MustParse("2")),
					},
					ResourceGroups: []kueue.ResourceGroup{
						{
							CoveredResources: []corev1.ResourceName{corev1.ResourceCPU, corev1.ResourceMemory},
							Flavors: []kueue.FlavorQuotas{
								*utiltestingapi.MakeFlavorQuotas("alpha").
									Resource(corev1.ResourceCPU, "4", "1", "2").
									Resource(corev1.ResourceMemory, "8Gi", "2Gi", "4Gi").
									Obj(),
							},
						},
					},
				},
			},
		},
		"create cohort client dry-run yaml": {
			args: []string{"co", "my-cohort", "--parent", "parent-cohort", "--dry-run=client", "-o", "yaml"},
			wantOut: `apiVersion: kueue.x-k8s.io/v1beta2
kind: Cohort
metadata:
  name: my-cohort
spec:
  parentName: parent-cohort
status: {}
`,
		},
		"reject missing name": {
			args:    []string{},
			wantErr: cmpopts.AnyError,
		},
		"reject invalid fair sharing weight": {
			args:    []string{"my-cohort", "--fair-sharing-weight", "-5"},
			wantErr: cmpopts.AnyError,
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			clientset := fake.NewSimpleClientset()
			tcg := cmdtesting.NewTestClientGetter().WithKueueClientset(clientset)
			streams, _, out, outErr := genericiooptions.NewTestIOStreams()

			cmd := NewCreateCmd(tcg, streams)
			cmd.SilenceErrors = true
			cmd.SilenceUsage = true
			args := append([]string{"cohort"}, tc.args...)
			if len(tc.args) > 0 && tc.args[0] == "co" {
				args = tc.args
			}
			cmd.SetArgs(args)

			err := cmd.Execute()
			if diff := cmp.Diff(tc.wantErr, err, cmpopts.EquateErrors()); diff != "" {
				t.Errorf("Unexpected error (-want/+got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantOut, out.String()); diff != "" {
				t.Errorf("Unexpected output (-want/+got):\n%s", diff)
			}
			if gotErr := outErr.String(); gotErr != "" {
				t.Errorf("Unexpected stderr: %q", gotErr)
			}
			if tc.wantCohort != nil {
				gotCohort, getErr := clientset.KueueV1beta2().Cohorts().Get(t.Context(), tc.wantCohort.Name, metav1.GetOptions{})
				if getErr != nil {
					t.Fatalf("Expected cohort to be created, got error: %v", getErr)
				}
				if diff := cmp.Diff(tc.wantCohort, gotCohort); diff != "" {
					t.Errorf("Unexpected created cohort (-want/+got):\n%s", diff)
				}
			}
		})
	}
}

func TestCreateCohortFlagCompletions(t *testing.T) {
	tcg := cmdtesting.NewTestClientGetter().WithKueueClientset(fake.NewSimpleClientset(
		utiltestingapi.MakeCohort("cohort1").Obj(),
	))
	streams, _, _, _ := genericiooptions.NewTestIOStreams()
	cmd := NewCohortCmd(tcg, streams)

	fn, found := cmd.GetFlagCompletionFunc(parentCohort)
	if !found || fn == nil {
		t.Fatalf("No completion function registered for flag %s", parentCohort)
	}
	comps, directive := fn(cmd, nil, "")
	if diff := cmp.Diff([]string{"cohort1"}, comps); diff != "" {
		t.Errorf("Unexpected completions (-want/+got):\n%s", diff)
	}
	if diff := cmp.Diff(cobra.ShellCompDirectiveNoFileComp, directive); diff != "" {
		t.Errorf("Unexpected directive (-want/+got):\n%s", diff)
	}
}
