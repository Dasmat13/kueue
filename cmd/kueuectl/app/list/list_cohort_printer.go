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
	"errors"
	"io"
	"strconv"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/duration"
	"k8s.io/cli-runtime/pkg/printers"
	"k8s.io/utils/clock"

	kueue "sigs.k8s.io/kueue/apis/kueue/v1beta2"
)

type listCohortPrinter struct {
	clock        clock.Clock
	printOptions printers.PrintOptions
}

var _ printers.ResourcePrinter = (*listCohortPrinter)(nil)

func (p *listCohortPrinter) PrintObj(obj runtime.Object, out io.Writer) error {
	printer := printers.NewTablePrinter(p.printOptions)

	list, ok := obj.(*kueue.CohortList)
	if !ok {
		return errors.New("invalid object type")
	}

	table := &metav1.Table{
		ColumnDefinitions: []metav1.TableColumnDefinition{
			{Name: "Name", Type: "string", Format: "name"},
			{Name: "Parent", Type: "string"},
			{Name: "Fair Sharing Weight", Type: "string"},
			{Name: "Weighted Share", Type: "string"},
			{Name: "Age", Type: "string"},
		},
		Rows: p.printCohortList(list),
	}

	return printer.PrintObj(table, out)
}

func (p *listCohortPrinter) WithHeaders(f bool) *listCohortPrinter {
	p.printOptions.NoHeaders = !f
	return p
}

func (p *listCohortPrinter) WithClock(c clock.Clock) *listCohortPrinter {
	p.clock = c
	return p
}

func newCohortTablePrinter() *listCohortPrinter {
	return &listCohortPrinter{
		clock: clock.RealClock{},
	}
}

func (p *listCohortPrinter) printCohortList(list *kueue.CohortList) []metav1.TableRow {
	rows := make([]metav1.TableRow, len(list.Items))
	for index := range list.Items {
		rows[index] = p.printCohort(&list.Items[index])
	}
	return rows
}

func (p *listCohortPrinter) printCohort(cohort *kueue.Cohort) metav1.TableRow {
	row := metav1.TableRow{
		Object: runtime.RawExtension{Object: cohort},
	}

	var fairSharingWeight string
	if cohort.Spec.FairSharing != nil && cohort.Spec.FairSharing.Weight != nil {
		fairSharingWeight = cohort.Spec.FairSharing.Weight.String()
	}

	var weightedShare string
	if cohort.Status.FairSharing != nil {
		weightedShare = strconv.FormatInt(cohort.Status.FairSharing.WeightedShare, 10)
	}

	row.Cells = []any{
		cohort.Name,
		cohort.Spec.ParentName,
		fairSharingWeight,
		weightedShare,
		duration.HumanDuration(p.clock.Since(cohort.CreationTimestamp.Time)),
	}

	return row
}
