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
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/api/validate/content"
	apimachineryvalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/util/sets"

	kueue "sigs.k8s.io/kueue/apis/kueue/v1beta2"
)

const (
	nominalQuota   = "nominal-quota"
	borrowingLimit = "borrowing-limit"
	lendingLimit   = "lending-limit"
)

var (
	errMisconfiguredFlavor = errors.New("misconfigured flavor")

	// Checks only the structure; names and quantities are validated later.
	flavorQuotaSpecRegexp = regexp.MustCompile(`^[^\s:;=]+:([^\s:;=]+=[^\s:;=]+;)*[^\s:;=]+=[^\s:;=]+;?$`)
)

func parseResourceGroups(nominalQuotaSpecs, borrowingLimitSpecs, lendingLimitSpecs []string) ([]kueue.ResourceGroup, error) {
	nominalQuotas, err := parseUserSpecifiedResourceQuotas(nominalQuotaSpecs, nominalQuota)
	if err != nil {
		return nil, err
	}

	borrowingLimits, err := parseUserSpecifiedResourceQuotas(borrowingLimitSpecs, borrowingLimit)
	if err != nil {
		return nil, err
	}

	lendingLimits, err := parseUserSpecifiedResourceQuotas(lendingLimitSpecs, lendingLimit)
	if err != nil {
		return nil, err
	}

	resourceGroups, err := mergeResourcesByFlavor(slices.Concat(nominalQuotas, borrowingLimits, lendingLimits))
	if err != nil {
		return nil, err
	}

	return mergeFlavorsByCoveredResources(resourceGroups)
}

func parseUserSpecifiedResourceQuotas(resources []string, quotaType string) ([]kueue.ResourceGroup, error) {
	var resourceGroups []kueue.ResourceGroup

	for _, r := range resources {
		if !flavorQuotaSpecRegexp.MatchString(r) {
			return resourceGroups, fmt.Errorf("invalid resources specification %q in --%s, expected FLAVOR:RESOURCE=QUANTITY[;RESOURCE=QUANTITY...]", r, quotaType)
		}

		rg, err := toResourceGroup(r, quotaType)
		if err != nil {
			return resourceGroups, err
		}

		resourceGroups = append(resourceGroups, rg)
	}

	return resourceGroups, nil
}

func toResourceGroup(spec, quotaType string) (kueue.ResourceGroup, error) {
	flavorName, userSpecifiedResources := parseKeyValue(spec, ":")
	// The spec regex allows a single trailing ";", which would otherwise
	// produce an empty resource spec after splitting.
	resourceSpecs := strings.Split(strings.TrimSuffix(userSpecifiedResources, ";"), ";")
	flavorQuotas, err := toFlavorQuotas(flavorName, resourceSpecs, quotaType)
	if err != nil {
		return kueue.ResourceGroup{}, err
	}

	return kueue.ResourceGroup{
		CoveredResources: getCoveredResources(resourceSpecs),
		Flavors: []kueue.FlavorQuotas{
			flavorQuotas,
		},
	}, nil
}

func getCoveredResources(resourceSpecs []string) []corev1.ResourceName {
	coveredResources := make([]corev1.ResourceName, 0, len(resourceSpecs))
	for _, spec := range resourceSpecs {
		resourceName, _ := parseKeyValue(spec, "=")
		coveredResources = append(coveredResources, corev1.ResourceName(resourceName))
	}

	return coveredResources
}

func toFlavorQuotas(name string, resourceSpecs []string, quotaType string) (kueue.FlavorQuotas, error) {
	// Same rules as the ResourceFlavorReference CRD.
	if errs := content.IsDNS1123Subdomain(name); len(errs) > 0 {
		return kueue.FlavorQuotas{}, fmt.Errorf("invalid flavor name %q in --%s: %s", name, quotaType, strings.Join(errs, "; "))
	}
	resourceQuotas := make([]kueue.ResourceQuota, 0, len(resourceSpecs))
	seen := sets.New[corev1.ResourceName]()
	for _, spec := range resourceSpecs {
		rq, err := toResourceQuota(spec, quotaType)
		if err != nil {
			return kueue.FlavorQuotas{}, fmt.Errorf("%w %q: %w", errMisconfiguredFlavor, name, err)
		}
		if seen.Has(rq.Name) {
			return kueue.FlavorQuotas{}, fmt.Errorf("%w %q: resource %q is specified more than once in --%s", errMisconfiguredFlavor, name, rq.Name, quotaType)
		}
		seen.Insert(rq.Name)

		resourceQuotas = append(resourceQuotas, rq)
	}

	return kueue.FlavorQuotas{
		Name:      kueue.ResourceFlavorReference(name),
		Resources: resourceQuotas,
	}, nil
}

func toResourceQuota(spec, quotaType string) (kueue.ResourceQuota, error) {
	name, quota := parseKeyValue(spec, "=")
	// Same check as the ClusterQueue webhook.
	if errs := content.IsLabelKey(name); len(errs) > 0 {
		return kueue.ResourceQuota{}, fmt.Errorf("invalid resource name %q in --%s: %s", name, quotaType, strings.Join(errs, "; "))
	}
	rq := kueue.ResourceQuota{
		Name: corev1.ResourceName(name),
	}

	quantity, err := resource.ParseQuantity(quota)
	if err != nil {
		return kueue.ResourceQuota{}, fmt.Errorf("invalid resource quota %q for resource %q in --%s: %w", quota, name, quotaType, err)
	}
	if quantity.Sign() < 0 {
		return kueue.ResourceQuota{}, fmt.Errorf("invalid resource quota %q for resource %q in --%s: %s", quota, name, quotaType, apimachineryvalidation.IsNegativeErrorMsg)
	}

	switch quotaType {
	case nominalQuota:
		rq.NominalQuota = quantity
	case borrowingLimit:
		rq.BorrowingLimit = new(quantity)
	case lendingLimit:
		rq.LendingLimit = new(quantity)
	}

	return rq, nil
}

func parseKeyValue(str, sep string) (string, string) {
	pair := strings.SplitN(str, sep, 2)
	if len(pair) == 1 {
		return pair[0], ""
	}
	return pair[0], pair[1]
}

func mergeResourcesByFlavor(resourceGroups []kueue.ResourceGroup) ([]kueue.ResourceGroup, error) {
	var mergedResources []kueue.ResourceGroup

	indexByFlavor := make(map[kueue.ResourceFlavorReference]int)
	var index int
	for _, rg := range resourceGroups {
		flavorName := rg.Flavors[0].Name
		idx, found := indexByFlavor[flavorName]
		if !found {
			// --nominal-quota entries come first, so a limit entry here has no nominal quota.
			if quotaType := quotaTypeOf(rg.Flavors[0].Resources[0]); quotaType != nominalQuota {
				return mergedResources, fmt.Errorf("%w %q: flavor is set in --%s but has no matching --%s", errMisconfiguredFlavor, flavorName, quotaType, nominalQuota)
			}
			mergedResources = append(mergedResources, rg)
			indexByFlavor[flavorName] = index
			index++
			continue
		}

		var err error
		mergedResources[idx].Flavors[0].Resources, err = mergeResourceQuotas(mergedResources[idx].Flavors[0].Resources, rg.Flavors[0].Resources)
		if err != nil {
			return mergedResources, fmt.Errorf("%w %q: %w", errMisconfiguredFlavor, flavorName, err)
		}
	}

	return mergedResources, nil
}

// mergeResourceQuotas merges rQuotas2, the ResourceQuotas freshly parsed from
// one flag for a flavor, into rQuotas1, the quotas already accumulated for that
// flavor. Flags are concatenated in nominal, borrowing, lending order, so when
// --nominal-quota names the flavor it is always the first list seen.
//
// Every resource in rQuotas1 is kept, whether or not rQuotas2 mentions it,
// because borrowingLimit and lendingLimit are optional per resource. A resource
// that appears only in rQuotas2 is rejected rather than silently dropped, as is
// a resource whose value is given twice by the same flag.
func mergeResourceQuotas(rQuotas1, rQuotas2 []kueue.ResourceQuota) ([]kueue.ResourceQuota, error) {
	mergedResourceQuotas := make([]kueue.ResourceQuota, 0, len(rQuotas1))
	matched := make([]bool, len(rQuotas2))

	for _, rq1 := range rQuotas1 {
		idx := slices.IndexFunc(rQuotas2, func(rq kueue.ResourceQuota) bool { return rq.Name == rq1.Name })
		if idx != -1 {
			matched[idx] = true
			rq2 := rQuotas2[idx]
			// --nominal-quota is always the first list for a flavor, so a matched
			// nominal entry in rQuotas2 is a repeat regardless of its value.
			quotaType := quotaTypeOf(rq2)
			if quotaType == nominalQuota ||
				(quotaType == borrowingLimit && rq1.BorrowingLimit != nil) ||
				(quotaType == lendingLimit && rq1.LendingLimit != nil) {
				return nil, fmt.Errorf("resource %q is specified more than once in --%s", rq1.Name, quotaType)
			}
			if rq1.BorrowingLimit == nil {
				rq1.BorrowingLimit = rq2.BorrowingLimit
			}
			if rq1.LendingLimit == nil {
				rq1.LendingLimit = rq2.LendingLimit
			}
		}
		mergedResourceQuotas = append(mergedResourceQuotas, rq1)
	}

	for idx, rq2 := range rQuotas2 {
		if matched[idx] {
			continue
		}
		quotaType := quotaTypeOf(rq2)
		if quotaType == nominalQuota {
			return nil, fmt.Errorf("flavor is specified more than once in --%s", nominalQuota)
		}
		return nil, fmt.Errorf("resource %q is set in --%s but has no matching --%s", rq2.Name, quotaType, nominalQuota)
	}

	return mergedResourceQuotas, nil
}

// quotaTypeOf returns the flag a freshly parsed ResourceQuota came from.
// toResourceQuota sets exactly one of the three fields, so the set field
// identifies the flag. Only call it on an unmerged ResourceQuota.
func quotaTypeOf(rq kueue.ResourceQuota) string {
	switch {
	case rq.BorrowingLimit != nil:
		return borrowingLimit
	case rq.LendingLimit != nil:
		return lendingLimit
	default:
		return nominalQuota
	}
}

func mergeFlavorsByCoveredResources(resourceGroups []kueue.ResourceGroup) ([]kueue.ResourceGroup, error) {
	var mergedResources []kueue.ResourceGroup

	for _, rg := range resourceGroups {
		resourceGroupResources := sets.New(rg.CoveredResources...)
		// Merged groups are disjoint, so a group equal to rg is the only one sharing resources with it.
		idx := slices.IndexFunc(mergedResources, func(existing kueue.ResourceGroup) bool {
			return resourceGroupResources.HasAny(existing.CoveredResources...)
		})
		if idx == -1 {
			mergedResources = append(mergedResources, rg)
			continue
		}

		existing := mergedResources[idx]
		if !resourceGroupResources.Equal(sets.New(existing.CoveredResources...)) {
			return mergedResources, fmt.Errorf("invalid resource group: flavor %q covers %v but flavor %q covers %v; flavors that share a resource must cover the same resources",
				rg.Flavors[0].Name, rg.CoveredResources, existing.Flavors[0].Name, existing.CoveredResources)
		}

		// The webhook requires resources in coveredResources order.
		for i := range rg.Flavors {
			slices.SortFunc(rg.Flavors[i].Resources, func(a, b kueue.ResourceQuota) int {
				return cmp.Compare(slices.Index(existing.CoveredResources, a.Name), slices.Index(existing.CoveredResources, b.Name))
			})
		}
		mergedResources[idx].Flavors = append(mergedResources[idx].Flavors, rg.Flavors...)
	}

	return mergedResources, nil
}
