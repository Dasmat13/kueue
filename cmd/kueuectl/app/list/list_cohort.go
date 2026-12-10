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
	"context"
	"fmt"

	"github.com/spf13/cobra"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/cli-runtime/pkg/genericiooptions"
	"k8s.io/cli-runtime/pkg/printers"
	"k8s.io/kubectl/pkg/util/templates"
	"k8s.io/utils/clock"

	kueue "sigs.k8s.io/kueue/apis/kueue/v1beta2"
	"sigs.k8s.io/kueue/client-go/clientset/versioned/scheme"
	kueuev1beta2 "sigs.k8s.io/kueue/client-go/clientset/versioned/typed/kueue/v1beta2"
	"sigs.k8s.io/kueue/cmd/kueuectl/app/clientgetter"
	"sigs.k8s.io/kueue/cmd/kueuectl/app/completion"
	"sigs.k8s.io/kueue/cmd/kueuectl/app/flags"
	"sigs.k8s.io/kueue/cmd/kueuectl/app/listlimit"
)

var (
	cohortLong = listLongDesc(`
		Lists all Cohorts, potentially limiting output to those
		belonging to a parent Cohort and matching the label or field selector.
	`)
	cohortExample = templates.Examples(`
		# List Cohorts
		kueuectl list cohort

		# List Cohorts with parent
		kueuectl list cohort --parent parent-cohort
	`)
)

type CohortOptions struct {
	Clock      clock.Clock
	PrintFlags *genericclioptions.PrintFlags

	Limit         int64
	LabelSelector string
	FieldSelector string
	ParentFilter  string

	Client kueuev1beta2.KueueV1beta2Interface

	genericiooptions.IOStreams
}

func NewCohortOptions(streams genericiooptions.IOStreams, clock clock.Clock) *CohortOptions {
	return &CohortOptions{
		PrintFlags: genericclioptions.NewPrintFlags("").WithTypeSetter(scheme.Scheme),
		IOStreams:  streams,
		Clock:      clock,
	}
}

func NewCohortCmd(clientGetter clientgetter.ClientGetter, streams genericiooptions.IOStreams, clock clock.Clock) *cobra.Command {
	o := NewCohortOptions(streams, clock)

	cmd := &cobra.Command{
		Use:                   "cohort [--parent PARENT_COHORT_NAME] [--selector key1=value1] [--field-selector key1=value1]",
		DisableFlagsInUseLine: true,
		Aliases:               []string{"co"},
		Short:                 "List Cohorts",
		Long:                  cohortLong,
		Example:               cohortExample,
		Args:                  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			if err := o.Complete(clientGetter); err != nil {
				return err
			}
			return o.Run(cmd.Context())
		},
	}

	flags.AddPrintFlags(cmd, o.PrintFlags)

	addFieldSelectorFlagVar(cmd, &o.FieldSelector)
	addLabelSelectorFlagVar(cmd, &o.LabelSelector)
	addParentFilterFlagVar(cmd, &o.ParentFilter)

	cobra.CheckErr(cmd.RegisterFlagCompletionFunc("parent", completion.CohortNameFunc(clientGetter)))

	return cmd
}

// Complete initializes the list request limit and client.
func (o *CohortOptions) Complete(clientGetter clientgetter.ClientGetter) error {
	var err error

	o.Limit, err = listlimit.ListRequestLimit()
	if err != nil {
		return err
	}

	clientset, err := clientGetter.KueueClientSet()
	if err != nil {
		return err
	}

	o.Client = clientset.KueueV1beta2()

	return nil
}

func (o *CohortOptions) ToPrinter(headers bool) (printers.ResourcePrinterFunc, error) {
	if !o.PrintFlags.OutputFlagSpecified() {
		printer := newCohortTablePrinter().
			WithHeaders(headers).
			WithClock(o.Clock)
		return printer.PrintObj, nil
	}

	printer, err := o.PrintFlags.ToPrinter()
	if err != nil {
		return nil, err
	}

	return printer.PrintObj, nil
}

// Run prints the Cohorts.
func (o *CohortOptions) Run(ctx context.Context) error {
	var totalCount int

	opts := metav1.ListOptions{
		LabelSelector: o.LabelSelector,
		FieldSelector: o.FieldSelector,
		Limit:         o.Limit,
	}

	tabWriter := printers.GetNewTabWriter(o.Out)
	pager := newPagedListPrinter(o.PrintFlags.OutputFlagSpecified())

	for {
		headers := totalCount == 0

		list, err := o.Client.Cohorts().List(ctx, opts)
		if err != nil {
			return err
		}

		o.filterList(list)

		totalCount += len(list.Items)

		if len(list.Items) > 0 || o.PrintFlags.OutputFlagSpecified() {
			printer, err := o.ToPrinter(headers)
			if err != nil {
				return err
			}

			if err := pager.printPage(list, list.Continue == "", printer, tabWriter); err != nil {
				return err
			}
		}

		if list.Continue != "" {
			opts.Continue = list.Continue
			continue
		}

		if totalCount == 0 {
			fmt.Fprintln(o.ErrOut, "No resources found")
			return nil
		}

		return tabWriter.Flush()
	}
}

func (o *CohortOptions) filterList(cl *kueue.CohortList) {
	if len(o.ParentFilter) == 0 {
		return
	}

	filtered := make([]kueue.Cohort, 0, len(cl.Items))
	for _, c := range cl.Items {
		if c.Spec.ParentName != kueue.CohortReference(o.ParentFilter) {
			continue
		}
		filtered = append(filtered, c)
	}
	cl.Items = filtered
}
