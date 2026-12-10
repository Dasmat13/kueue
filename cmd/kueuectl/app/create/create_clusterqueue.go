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

	"github.com/spf13/cobra"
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
	cohort                       = "cohort"
	queuingStrategy              = "queuing-strategy"
	namespaceSelector            = "namespace-selector"
	reclaimWithinCohort          = "reclaim-within-cohort"
	preemptionWithinClusterQueue = "preemption-within-cluster-queue"
)

var (
	cqLong    = templates.LongDesc(`Creates a ClusterQueue with the given name.`)
	cqExample = templates.Examples(`
		# Create a ClusterQueue
  		kueuectl create clusterqueue my-cluster-queue
  
  		# Create a ClusterQueue with cohort, namespace selector and other details
		kueuectl create clusterqueue my-cluster-queue \
		--cohort cohortname \
		--queuing-strategy StrictFIFO \
		--namespace-selector fooX=barX,fooY=barY \
		--reclaim-within-cohort Any \
		--preemption-within-cluster-queue LowerPriority
  
  		# Create a ClusterQueue with nominal quota and one resource flavor named alpha
  		kueuectl create clusterqueue my-cluster-queue --nominal-quota "alpha:cpu=9;memory=36Gi"
  
		# Create a ClusterQueue with multiple resource flavors named alpha and beta
		kueuectl create clusterqueue my-cluster-queue \
		--cohort cohortname \
		--nominal-quota "alpha:cpu=9;memory=36Gi;nvidia.com/gpu=10,beta:cpu=18;memory=72Gi;nvidia.com/gpu=20" \
		--borrowing-limit "alpha:cpu=1;memory=1Gi;nvidia.com/gpu=1,beta:cpu=2;memory=2Gi;nvidia.com/gpu=2" \
		--lending-limit "alpha:cpu=1;memory=1Gi;nvidia.com/gpu=1,beta:cpu=2;memory=2Gi;nvidia.com/gpu=2"
	`)
)

type ClusterQueueOptions struct {
	PrintFlags *genericclioptions.PrintFlags

	DryRunStrategy               dryrun.Strategy
	Name                         string
	Cohort                       string
	QueueingStrategy             kueue.QueueingStrategy
	NamespaceSelector            metav1.LabelSelector
	ReclaimWithinCohort          kueue.PreemptionPolicy
	PreemptionWithinClusterQueue kueue.PreemptionPolicy
	ResourceGroups               []kueue.ResourceGroup

	UserSpecifiedQueueingStrategy             string
	UserSpecifiedNamespaceSelector            map[string]string
	UserSpecifiedReclaimWithinCohort          string
	UserSpecifiedPreemptionWithinClusterQueue string
	UserSpecifiedNominalQuota                 []string
	UserSpecifiedBorrowingLimit               []string
	UserSpecifiedLendingLimit                 []string

	Client kueuev1beta2.KueueV1beta2Interface

	PrintObj printers.ResourcePrinterFunc

	genericiooptions.IOStreams
}

func NewClusterQueueOptions(streams genericiooptions.IOStreams) *ClusterQueueOptions {
	return &ClusterQueueOptions{
		PrintFlags:                   genericclioptions.NewPrintFlags("created").WithTypeSetter(scheme.Scheme),
		IOStreams:                    streams,
		QueueingStrategy:             kueue.BestEffortFIFO,
		ReclaimWithinCohort:          kueue.PreemptionPolicyNever,
		PreemptionWithinClusterQueue: kueue.PreemptionPolicyNever,
	}
}

func NewClusterQueueCmd(clientGetter clientgetter.ClientGetter, streams genericiooptions.IOStreams) *cobra.Command {
	o := NewClusterQueueOptions(streams)

	cmd := &cobra.Command{
		Use: "clusterqueue NAME " +
			"[--cohort COHORT_NAME] " +
			"[--queuing-strategy QUEUEING_STRATEGY] " +
			"[--namespace-selector KEY=VALUE] " +
			"[--reclaim-within-cohort PREEMPTION_POLICY] " +
			"[--preemption-within-cluster-queue PREEMPTION_POLICY] " +
			"[--nominal-quota RESOURCE_FLAVOR:RESOURCE=VALUE] " +
			"[--borrowing-limit RESOURCE_FLAVOR:RESOURCE=VALUE] " +
			"[--lending-limit RESOURCE_FLAVOR:RESOURCE=VALUE] " +
			"[--dry-run STRATEGY]",
		// To do not add "[flags]" suffix on the end of usage line
		DisableFlagsInUseLine: true,
		Aliases:               []string{"cq"},
		Short:                 "Creates a clusterqueue",
		Long:                  cqLong,
		Example:               cqExample,
		Args:                  cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			err := o.Complete(clientGetter, cmd, args)
			if err != nil {
				return err
			}
			err = o.validate()
			if err != nil {
				return err
			}
			return o.Run(cmd.Context())
		},
	}

	flags.AddPrintFlags(cmd, o.PrintFlags)

	cmd.Flags().StringVar(&o.Cohort, cohort, o.Cohort,
		"The cohort that this ClusterQueue belongs to.")
	cmd.Flags().StringVar(&o.UserSpecifiedQueueingStrategy, queuingStrategy, "",
		"The queueing strategy of the workloads across the queues in this ClusterQueue.")
	cmd.Flags().StringToStringVar(&o.UserSpecifiedNamespaceSelector, namespaceSelector, map[string]string{},
		"Defines which namespaces are allowed to submit workloads to this clusterQueue.")
	cmd.Flags().StringVar(&o.UserSpecifiedReclaimWithinCohort, reclaimWithinCohort, "",
		"Determines whether a pending Workload can preempt Workloads from other ClusterQueues in the cohort that are using more than their nominal quota.")
	cmd.Flags().StringVar(&o.UserSpecifiedPreemptionWithinClusterQueue, preemptionWithinClusterQueue, "",
		"Determines whether a pending Workload that doesn't fit within the nominal quota for its ClusterQueue, can preempt active Workloads in the ClusterQueue.")
	cmd.Flags().StringSliceVar(&o.UserSpecifiedNominalQuota, nominalQuota, []string{},
		"The quantity of this resource that is available for Workloads admitted by this ClusterQueue at a point in time.")
	cmd.Flags().StringSliceVar(&o.UserSpecifiedBorrowingLimit, borrowingLimit, []string{},
		"The maximum amount of quota for the [flavor, resource] combination that this ClusterQueue is allowed to borrow from the unused quota of other ClusterQueues in the same cohort.")
	cmd.Flags().StringSliceVar(&o.UserSpecifiedLendingLimit, lendingLimit, []string{},
		"The maximum amount of unused quota for the [flavor, resource] combination that this ClusterQueue can lend to other ClusterQueues in the same cohort.")

	cobra.CheckErr(cmd.RegisterFlagCompletionFunc(cohort, completion.CohortNameFunc(clientGetter)))
	cobra.CheckErr(cmd.RegisterFlagCompletionFunc(queuingStrategy, cobra.FixedCompletions([]string{string(kueue.BestEffortFIFO), string(kueue.StrictFIFO)}, cobra.ShellCompDirectiveNoFileComp)))
	cobra.CheckErr(
		cmd.RegisterFlagCompletionFunc(
			reclaimWithinCohort,
			cobra.FixedCompletions([]string{string(kueue.PreemptionPolicyNever), string(kueue.PreemptionPolicyLowerPriority), string(kueue.PreemptionPolicyAny)}, cobra.ShellCompDirectiveNoFileComp),
		),
	)
	cobra.CheckErr(
		cmd.RegisterFlagCompletionFunc(
			preemptionWithinClusterQueue,
			cobra.FixedCompletions(
				[]string{
					string(kueue.PreemptionPolicyNever),
					string(kueue.PreemptionPolicyLowerPriority),
					string(kueue.PreemptionPolicyLowerOrNewerEqualPriority),
				},
				cobra.ShellCompDirectiveNoFileComp,
			),
		),
	)

	return cmd
}

// Complete completes all the required options
func (o *ClusterQueueOptions) Complete(clientGetter clientgetter.ClientGetter, cmd *cobra.Command, args []string) error {
	o.Name = args[0]

	if cmd.Flags().Changed(queuingStrategy) {
		o.QueueingStrategy = kueue.QueueingStrategy(o.UserSpecifiedQueueingStrategy)
	}

	if cmd.Flags().Changed(namespaceSelector) {
		o.NamespaceSelector = metav1.LabelSelector{
			MatchLabels: o.UserSpecifiedNamespaceSelector,
		}
	}

	if cmd.Flags().Changed(reclaimWithinCohort) {
		o.ReclaimWithinCohort = kueue.PreemptionPolicy(o.UserSpecifiedReclaimWithinCohort)
	}

	if cmd.Flags().Changed(preemptionWithinClusterQueue) {
		o.PreemptionWithinClusterQueue = kueue.PreemptionPolicy(o.UserSpecifiedPreemptionWithinClusterQueue)
	}

	var err error
	if cmd.Flags().Changed(nominalQuota) || cmd.Flags().Changed(borrowingLimit) || cmd.Flags().Changed(lendingLimit) {
		err = o.parseResourceGroups()
	}
	if err != nil {
		return err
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

	err = dryrun.PrintFlagsWithStrategy(o.PrintFlags, o.DryRunStrategy)
	if err != nil {
		return err
	}

	printer, err := o.PrintFlags.ToPrinter()
	if err != nil {
		return err
	}

	o.PrintObj = printer.PrintObj

	return nil
}

// Validate validates required fields are set to support structured generation
func (o *ClusterQueueOptions) validate() error {
	if len(o.Name) == 0 {
		return errors.New("name must be specified")
	}

	return nil
}

// Run create clusterqueue
func (o *ClusterQueueOptions) Run(ctx context.Context) error {
	cq := o.createClusterQueue()
	if o.DryRunStrategy != dryrun.Client {
		var (
			createOptions metav1.CreateOptions
			err           error
		)
		if o.DryRunStrategy == dryrun.Server {
			createOptions.DryRun = []string{metav1.DryRunAll}
		}
		cq, err = o.Client.ClusterQueues().Create(ctx, cq, createOptions)
		if err != nil {
			return err
		}
	}
	return o.PrintObj(cq, o.Out)
}

func (o *ClusterQueueOptions) createClusterQueue() *kueue.ClusterQueue {
	return &kueue.ClusterQueue{
		APIVersion: kueue.SchemeGroupVersion.String(), Kind: "ClusterQueue",
		Name: o.Name,
		Spec: kueue.ClusterQueueSpec{
			CohortName:        kueue.CohortReference(o.Cohort),
			QueueingStrategy:  o.QueueingStrategy,
			NamespaceSelector: &o.NamespaceSelector,
			Preemption: &kueue.ClusterQueuePreemption{
				ReclaimWithinCohort: o.ReclaimWithinCohort,
				WithinClusterQueue:  o.PreemptionWithinClusterQueue,
			},
			ResourceGroups: o.ResourceGroups,
		},
	}
}

func (o *ClusterQueueOptions) parseResourceGroups() error {
	resourceGroups, err := parseResourceGroups(o.UserSpecifiedNominalQuota, o.UserSpecifiedBorrowingLimit, o.UserSpecifiedLendingLimit)
	if err != nil {
		return err
	}

	o.ResourceGroups = resourceGroups

	return nil
}
