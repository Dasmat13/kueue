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
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/api/resource"
	apimachineryvalidation "k8s.io/apimachinery/pkg/api/validation"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/cli-runtime/pkg/genericiooptions"
	"k8s.io/cli-runtime/pkg/printers"
	"k8s.io/kubectl/pkg/util/templates"

	kueue "sigs.k8s.io/kueue/apis/kueue/v1beta2"
	"sigs.k8s.io/kueue/client-go/clientset/versioned/scheme"
	kueuev1beta2 "sigs.k8s.io/kueue/client-go/clientset/versioned/typed/kueue/v1beta2"
	"sigs.k8s.io/kueue/cmd/kueuectl/app/clientgetter"
	"sigs.k8s.io/kueue/cmd/kueuectl/app/completion"
	"sigs.k8s.io/kueue/cmd/kueuectl/app/dryrun"
	"sigs.k8s.io/kueue/cmd/kueuectl/app/flags"
)

const (
	parentCohort      = "parent"
	fairSharingWeight = "fair-sharing-weight"
)

var minPositiveFairSharingWeight = resource.MustParse("1n")

var (
	cohortLong    = templates.LongDesc(`Creates a Cohort with the given name.`)
	cohortExample = templates.Examples(`
		# Create a Cohort
		kueuectl create cohort my-cohort

		# Create a Cohort with parent and FairSharing weight
		kueuectl create cohort my-cohort \
		--parent parent-cohort \
		--fair-sharing-weight 2

		# Create a Cohort with nominal quota and limits
		kueuectl create cohort my-cohort \
		--parent parent-cohort \
		--nominal-quota "alpha:cpu=9;memory=36Gi" \
		--borrowing-limit "alpha:cpu=1;memory=1Gi" \
		--lending-limit "alpha:cpu=1;memory=1Gi"
	`)
)

type CohortOptions struct {
	PrintFlags *genericclioptions.PrintFlags

	DryRunStrategy dryrun.Strategy
	Name           string
	ParentName     string
	FairSharing    *kueue.FairSharing
	ResourceGroups []kueue.ResourceGroup

	UserSpecifiedFairSharingWeight string
	UserSpecifiedNominalQuota      []string
	UserSpecifiedBorrowingLimit    []string
	UserSpecifiedLendingLimit      []string

	Client kueuev1beta2.KueueV1beta2Interface

	PrintObj printers.ResourcePrinterFunc

	genericiooptions.IOStreams
}

func NewCohortOptions(streams genericiooptions.IOStreams) *CohortOptions {
	return &CohortOptions{
		PrintFlags: genericclioptions.NewPrintFlags("created").WithTypeSetter(scheme.Scheme),
		IOStreams:  streams,
	}
}

func NewCohortCmd(clientGetter clientgetter.ClientGetter, streams genericiooptions.IOStreams) *cobra.Command {
	o := NewCohortOptions(streams)

	cmd := &cobra.Command{
		Use: "cohort NAME " +
			"[--parent PARENT_COHORT_NAME] " +
			"[--fair-sharing-weight WEIGHT] " +
			"[--nominal-quota RESOURCE_FLAVOR:RESOURCE=VALUE] " +
			"[--borrowing-limit RESOURCE_FLAVOR:RESOURCE=VALUE] " +
			"[--lending-limit RESOURCE_FLAVOR:RESOURCE=VALUE] " +
			"[--dry-run STRATEGY]",
		DisableFlagsInUseLine: true,
		Aliases:               []string{"co"},
		Short:                 "Creates a cohort",
		Long:                  cohortLong,
		Example:               cohortExample,
		Args:                  cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			if err := o.Complete(clientGetter, cmd, args); err != nil {
				return err
			}
			if err := o.validate(); err != nil {
				return err
			}
			return o.Run(cmd.Context())
		},
	}

	flags.AddPrintFlags(cmd, o.PrintFlags)

	cmd.Flags().StringVar(&o.ParentName, parentCohort, o.ParentName,
		"The parent Cohort name that this Cohort belongs to.")
	cmd.Flags().StringVar(&o.UserSpecifiedFairSharingWeight, fairSharingWeight, "",
		"The FairSharing weight of this Cohort when competing for unused resources.")
	cmd.Flags().StringSliceVar(&o.UserSpecifiedNominalQuota, nominalQuota, []string{},
		"The quantity of this resource that is available as additional shared quota for Workloads admitted in this Cohort.")
	cmd.Flags().StringSliceVar(&o.UserSpecifiedBorrowingLimit, borrowingLimit, []string{},
		"The maximum amount of quota for the [flavor, resource] combination that this Cohort is allowed to borrow from its parent subtree.")
	cmd.Flags().StringSliceVar(&o.UserSpecifiedLendingLimit, lendingLimit, []string{},
		"The maximum amount of unused quota for the [flavor, resource] combination that this Cohort can lend to its parent subtree.")

	cobra.CheckErr(cmd.RegisterFlagCompletionFunc(parentCohort, completion.CohortNameFunc(clientGetter)))

	return cmd
}

// Complete completes all the required options.
func (o *CohortOptions) Complete(clientGetter clientgetter.ClientGetter, cmd *cobra.Command, args []string) error {
	o.Name = args[0]

	var err error
	if cmd.Flags().Changed(fairSharingWeight) {
		o.FairSharing, err = parseFairSharingWeight(o.UserSpecifiedFairSharingWeight)
		if err != nil {
			return err
		}
	}

	if cmd.Flags().Changed(nominalQuota) || cmd.Flags().Changed(borrowingLimit) || cmd.Flags().Changed(lendingLimit) {
		if err := o.parseResourceGroups(); err != nil {
			return err
		}
	}

	clientset, err := clientGetter.KueueClientSet()
	if err != nil {
		return err
	}

	o.Client = clientset.KueueV1beta2()

	o.DryRunStrategy, err = dryrun.GetStrategy(cmd)
	if err != nil {
		return err
	}

	if err := dryrun.PrintFlagsWithStrategy(o.PrintFlags, o.DryRunStrategy); err != nil {
		return err
	}

	printer, err := o.PrintFlags.ToPrinter()
	if err != nil {
		return err
	}

	o.PrintObj = printer.PrintObj

	return nil
}

func (o *CohortOptions) validate() error {
	if len(o.Name) == 0 {
		return errors.New("name must be specified")
	}

	return nil
}

// Run creates the Cohort resource.
func (o *CohortOptions) Run(ctx context.Context) error {
	cohort := o.createCohort()
	if o.DryRunStrategy != dryrun.Client {
		var (
			createOptions metav1.CreateOptions
			err           error
		)
		if o.DryRunStrategy == dryrun.Server {
			createOptions.DryRun = []string{metav1.DryRunAll}
		}
		cohort, err = o.Client.Cohorts().Create(ctx, cohort, createOptions)
		if err != nil {
			return err
		}
	}
	return o.PrintObj(cohort, o.Out)
}

func (o *CohortOptions) createCohort() *kueue.Cohort {
	return &kueue.Cohort{
		APIVersion: kueue.SchemeGroupVersion.String(),
		Kind:       "Cohort",
		Name:       o.Name,
		Spec: kueue.CohortSpec{
			ParentName:     kueue.CohortReference(o.ParentName),
			ResourceGroups: o.ResourceGroups,
			FairSharing:    o.FairSharing,
		},
	}
}

func (o *CohortOptions) parseResourceGroups() error {
	resourceGroups, err := parseResourceGroups(o.UserSpecifiedNominalQuota, o.UserSpecifiedBorrowingLimit, o.UserSpecifiedLendingLimit)
	if err != nil {
		return err
	}

	o.ResourceGroups = resourceGroups

	return nil
}

func parseFairSharingWeight(weight string) (*kueue.FairSharing, error) {
	quantity, err := resource.ParseQuantity(weight)
	if err != nil {
		return nil, fmt.Errorf("invalid fair sharing weight %q in --%s: %w", weight, fairSharingWeight, err)
	}
	if quantity.Sign() < 0 {
		return nil, fmt.Errorf("invalid fair sharing weight %q in --%s: %s", weight, fairSharingWeight, apimachineryvalidation.IsNegativeErrorMsg)
	}
	if quantity.Sign() > 0 && quantity.Cmp(minPositiveFairSharingWeight) <= 0 {
		return nil, fmt.Errorf("invalid fair sharing weight %q in --%s: when not 0, weight must be > 1n", weight, fairSharingWeight)
	}
	return &kueue.FairSharing{Weight: &quantity}, nil
}
