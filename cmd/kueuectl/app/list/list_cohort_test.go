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

package list

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/cli-runtime/pkg/genericiooptions"
	testingclock "k8s.io/utils/clock/testing"

	kueue "sigs.k8s.io/kueue/apis/kueue/v1beta2"
	"sigs.k8s.io/kueue/client-go/clientset/versioned/fake"
	"sigs.k8s.io/kueue/cmd/kueuectl/app/listlimit"
	cmdtesting "sigs.k8s.io/kueue/cmd/kueuectl/app/testing"
	utiltestingapi "sigs.k8s.io/kueue/pkg/util/testing/v1beta2"
)

func TestCohortRun(t *testing.T) {
	testStartTime := time.Now()

	cohort1 := utiltestingapi.MakeCohort("cohort1").
		Parent("parent1").
		FairWeight(resource.MustParse("2")).
		Label("key", "value1").
		Obj()
	cohort1.CreationTimestamp = metav1.NewTime(testStartTime.Add(-1 * time.Hour).Truncate(time.Second))
	cohort1.Status.FairSharing = &kueue.FairSharingStatus{WeightedShare: 10}

	cohort2 := utiltestingapi.MakeCohort("cohort2").
		Parent("parent2").
		FairWeight(resource.MustParse("500m")).
		Label("key", "value2").
		Obj()
	cohort2.CreationTimestamp = metav1.NewTime(testStartTime.Add(-2 * time.Hour).Truncate(time.Second))

	testCases := map[string]struct {
		objs       []runtime.Object
		listPages  []runtime.Object
		args       []string
		wantOut    string
		wantOutErr string
		wantErr    error
	}{
		"should print cohort list": {
			objs: []runtime.Object{cohort1, cohort2},
			wantOut: `NAME      PARENT    FAIR SHARING WEIGHT   WEIGHTED SHARE   AGE
cohort1   parent1   2                     10               60m
cohort2   parent2   500m                                   120m
`,
		},
		"should print cohort list filtered by parent": {
			args: []string{"--parent", "parent1"},
			objs: []runtime.Object{cohort1, cohort2},
			wantOut: `NAME      PARENT    FAIR SHARING WEIGHT   WEIGHTED SHARE   AGE
cohort1   parent1   2                     10               60m
`,
		},
		"should print no resources found with non-matching parent": {
			args:       []string{"--parent", "non-existent"},
			objs:       []runtime.Object{cohort1},
			wantOutErr: "No resources found\n",
		},
		"should print cohort list with label selector": {
			args: []string{"--selector", "key=value1"},
			objs: []runtime.Object{cohort1, cohort2},
			wantOut: `NAME      PARENT    FAIR SHARING WEIGHT   WEIGHTED SHARE   AGE
cohort1   parent1   2                     10               60m
`,
		},
		"should print cohort list with label selector (short flag)": {
			args: []string{"-l", "key=value2"},
			objs: []runtime.Object{cohort1, cohort2},
			wantOut: `NAME      PARENT    FAIR SHARING WEIGHT   WEIGHTED SHARE   AGE
cohort2   parent2   500m                                   120m
`,
		},
		"should print not found error": {
			wantOutErr: "No resources found\n",
		},
		"should print filtered paged table without duplicate headers": {
			args: []string{"--parent", "parent2"},
			listPages: []runtime.Object{
				&kueue.CohortList{
					Continue: "page2",
					Items:    []kueue.Cohort{*cohort1},
				},
				&kueue.CohortList{
					Items: []kueue.Cohort{*cohort2},
				},
			},
			wantOut: `NAME      PARENT    FAIR SHARING WEIGHT   WEIGHTED SHARE   AGE
cohort2   parent2   500m                                   120m
`,
		},
		"should print a single yaml document across pages": {
			args: []string{"-o", "yaml"},
			listPages: []runtime.Object{
				&kueue.CohortList{
					Continue: "page2",
					Items:    []kueue.Cohort{{Name: "a"}},
				},
				&kueue.CohortList{
					Items: []kueue.Cohort{{Name: "b"}},
				},
			},
			wantOut: `apiVersion: kueue.x-k8s.io/v1beta2
items:
- metadata:
    name: a
  spec: {}
  status: {}
- metadata:
    name: b
  spec: {}
  status: {}
kind: CohortList
metadata: {}
`,
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			streams, _, out, outErr := genericiooptions.NewTestIOStreams()

			clientset := fake.NewSimpleClientset(tc.objs...)
			if len(tc.listPages) > 0 {
				prependPagedListReactor(clientset, "cohorts", tc.listPages)
			}
			tcg := cmdtesting.NewTestClientGetter().WithKueueClientset(clientset)

			cmd := NewCohortCmd(tcg, streams, testingclock.NewFakeClock(testStartTime))
			cmd.SetArgs(tc.args)

			gotErr := cmd.Execute()
			if diff := cmp.Diff(tc.wantErr, gotErr, cmpopts.EquateErrors()); diff != "" {
				t.Errorf("Unexpected error (-want/+got)\n%s", diff)
			}

			if diff := cmp.Diff(tc.wantOut, out.String()); diff != "" {
				t.Errorf("Unexpected output (-want/+got)\n%s", diff)
			}

			if diff := cmp.Diff(tc.wantOutErr, outErr.String()); diff != "" {
				t.Errorf("Unexpected stderr (-want/+got)\n%s", diff)
			}
		})
	}
}

func TestCohortOptionsComplete(t *testing.T) {
	testCases := map[string]struct {
		envValue  string
		wantLimit int64
		wantErr   string
	}{
		"should use the default limit": {
			wantLimit: listlimit.DefaultListRequestLimit,
		},
		"should use the limit from the env var": {
			envValue:  "5",
			wantLimit: 5,
		},
		"should return an error for an invalid limit env var": {
			envValue: "invalid",
			wantErr:  `invalid list request limit: KUEUECTL_LIST_REQUEST_LIMIT="invalid" must be a non-negative integer`,
		},
		"should allow zero limit env var to disable pagination": {
			envValue:  "0",
			wantLimit: 0,
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			if tc.envValue != "" {
				t.Setenv(listlimit.KueuectlListRequestLimitEnvName, tc.envValue)
			}

			streams, _, _, _ := genericiooptions.NewTestIOStreams()
			tcg := cmdtesting.NewTestClientGetter().WithKueueClientset(fake.NewSimpleClientset())
			o := NewCohortOptions(streams, testingclock.NewFakeClock(time.Now()))

			gotErr := o.Complete(tcg)
			var gotErrStr string
			if gotErr != nil {
				gotErrStr = gotErr.Error()
			}
			if diff := cmp.Diff(tc.wantErr, gotErrStr); diff != "" {
				t.Errorf("Unexpected error (-want/+got)\n%s", diff)
			}

			if tc.wantErr == "" && o.Limit != tc.wantLimit {
				t.Errorf("Unexpected limit: got %d, want %d", o.Limit, tc.wantLimit)
			}
		})
	}
}

func TestListCohortFlagCompletions(t *testing.T) {
	tcg := cmdtesting.NewTestClientGetter().WithKueueClientset(fake.NewSimpleClientset(
		utiltestingapi.MakeCohort("cohort1").Obj(),
	))
	streams, _, _, _ := genericiooptions.NewTestIOStreams()
	cmd := NewCohortCmd(tcg, streams, testingclock.NewFakeClock(time.Now()))

	fn, found := cmd.GetFlagCompletionFunc("parent")
	if !found || fn == nil {
		t.Fatalf("No completion function registered for parent flag")
	}
	comps, directive := fn(cmd, nil, "")
	if diff := cmp.Diff([]string{"cohort1"}, comps); diff != "" {
		t.Errorf("Unexpected completions (-want/+got):\n%s", diff)
	}
	if diff := cmp.Diff(cobra.ShellCompDirectiveNoFileComp, directive); diff != "" {
		t.Errorf("Unexpected directive (-want/+got):\n%s", diff)
	}
}
