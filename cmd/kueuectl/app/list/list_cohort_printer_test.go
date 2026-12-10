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
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	testingclock "k8s.io/utils/clock/testing"

	kueue "sigs.k8s.io/kueue/apis/kueue/v1beta2"
	utiltestingapi "sigs.k8s.io/kueue/pkg/util/testing/v1beta2"
)

func TestCohortPrint(t *testing.T) {
	testStartTime := time.Now()

	cohortWithShare := utiltestingapi.MakeCohort("cohort-with-share").
		Parent("root").
		FairWeight(resource.MustParse("2")).
		Obj()
	cohortWithShare.CreationTimestamp = metav1.NewTime(testStartTime.Add(-2 * time.Hour).Truncate(time.Second))
	cohortWithShare.Status.FairSharing = &kueue.FairSharingStatus{WeightedShare: 150}

	rootCohort := utiltestingapi.MakeCohort("root").Obj()
	rootCohort.CreationTimestamp = metav1.NewTime(testStartTime.Add(-1 * time.Hour).Truncate(time.Second))

	testCases := map[string]struct {
		in  *kueue.CohortList
		out []metav1.TableRow
	}{
		"should print cohort list": {
			in: &kueue.CohortList{
				Items: []kueue.Cohort{
					*rootCohort,
					*cohortWithShare,
				},
			},
			out: []metav1.TableRow{
				{
					Cells:  []any{"root", kueue.CohortReference(""), "", "", "60m"},
					Object: runtime.RawExtension{Object: rootCohort},
				},
				{
					Cells:  []any{"cohort-with-share", kueue.CohortReference("root"), "2", "150", "120m"},
					Object: runtime.RawExtension{Object: cohortWithShare},
				},
			},
		},
	}
	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			p := newCohortTablePrinter().WithClock(testingclock.NewFakeClock(testStartTime))
			out := p.printCohortList(tc.in)
			if diff := cmp.Diff(tc.out, out); diff != "" {
				t.Errorf("Unexpected result (-want,+got):\n%s", diff)
			}
		})
	}
}
