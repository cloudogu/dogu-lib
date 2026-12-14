// Package doguchart derives the descriptor of a v3 dogu (doguv3.Descriptor) from its Helm chart.
//
// It is kept apart from package doguv3 because it depends on Helm. Consumers that only need
// the descriptor type or doguv3.Parse do not pull Helm into their binary.
package doguchart

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
	"helm.sh/helm/v4/pkg/chart/common"
	commonutil "helm.sh/helm/v4/pkg/chart/common/util"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/chart/v2/loader"
	chartutil "helm.sh/helm/v4/pkg/chart/v2/util"
	"helm.sh/helm/v4/pkg/engine"
	releaseutil "helm.sh/helm/v4/pkg/release/v1/util"

	"github.com/cloudogu/dogu-lib/doguv3"
)

const (
	appVersionAnnotationPrefix = "dogu.cloudogu.com/application."
	doguApiVersionAnnotation   = "dogu.cloudogu.com/api-version"
	displayNameAnnotation      = "dogu.cloudogu.com/display-name"

	doguApiPrefix = "k8s.cloudogu.com/"

	expositionKind             = "Exposition"
	serviceAccountProducerKind = "ServiceAccountProducer"
	serviceAccountRequestKind  = "ServiceAccountRequest"
	warpMenuEntryKind          = "WarpMenuEntry"

	mirrorPatchTemplateFile = "mirror-patch-tpl.yaml"
	doguUpgradesFile        = "dogu-upgrade.yaml"
	valuesMetadataFile      = "dogu-values-metadata.yaml"

	// Deprecated: legacy name of mirrorPatchTemplateFile. Remove once all dogu charts ship mirror-patch-tpl.yaml.
	legacyChartPatchTemplateFile = "chart-patch-tpl.yaml"

	renderReleaseName = "unpack-dogu"
	notesFileSuffix   = "NOTES.txt"
)

// Source describes where a dogu chart comes from. These fields cannot be derived from the chart itself.
type Source struct {
	// DoguNamespace is the namespace of the dogu, e.g. "official".
	DoguNamespace string
	// ChartURL is the OCI URL of the chart without tag.
	ChartURL string
	// PublishedAt is the creation time of the chart artifact. The zero value is allowed.
	PublishedAt time.Time
}

// ReadDescriptor derives the descriptor of a v3 dogu from its packaged Helm chart (.tgz).
//
// The chart templates are rendered offline with empty values.
// The result is deterministic: applications, images and configurable keys are sorted.
func ReadDescriptor(archive []byte, src Source) (*doguv3.Descriptor, error) {
	helmChart, err := loader.LoadArchive(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("failed to load chart archive of %s: %w", src.ChartURL, err)
	}

	apiVersion := helmChart.Metadata.Annotations[doguApiVersionAnnotation]
	if apiVersion != "v3" {
		return nil, fmt.Errorf("the Helm chart %s is no v3 Dogu - reported API version is %s", src.ChartURL, apiVersion)
	}

	images, err := findImages(helmChart)
	if err != nil {
		return nil, fmt.Errorf("failed to find images for chart %s: %w", src.ChartURL, err)
	}

	configurableKeys, err := findConfigurableKeys(helmChart)
	if err != nil {
		return nil, fmt.Errorf("failed to parse %s of chart %s: %w", valuesMetadataFile, src.ChartURL, err)
	}

	upgrades, err := findUpgrades(helmChart)
	if err != nil {
		return nil, fmt.Errorf("failed to parse %s of chart %s: %w", doguUpgradesFile, src.ChartURL, err)
	}

	resources, err := unpackChart(helmChart)
	if err != nil {
		return nil, fmt.Errorf("failed to unpack chart %s: %w", src.ChartURL, err)
	}

	categories, err := findCategories(resources)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve categories of chart %s: %w", src.ChartURL, err)
	}

	serviceAccounts, err := findServiceAccounts(resources)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve service accounts of chart %s: %w", src.ChartURL, err)
	}

	exposedPorts, err := findExposedPorts(resources)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve exposed ports of chart %s: %w", src.ChartURL, err)
	}

	return &doguv3.Descriptor{
		DoguNamespace:    src.DoguNamespace,
		Name:             helmChart.Metadata.Name,
		Version:          helmChart.Metadata.Version,
		AppVersion:       helmChart.Metadata.AppVersion,
		PublishedAt:      src.PublishedAt,
		DisplayName:      helmChart.Metadata.Annotations[displayNameAnnotation],
		Description:      helmChart.Metadata.Description,
		Categories:       categories,
		Tags:             helmChart.Metadata.Keywords,
		Logo:             helmChart.Metadata.Icon,
		URL:              helmChart.Metadata.Home,
		Chart:            src.ChartURL,
		Applications:     findApplications(helmChart.Metadata.Annotations),
		Images:           images,
		DoguApis:         findDoguAPIs(resources),
		ServiceAccounts:  serviceAccounts,
		ExposedPorts:     exposedPorts,
		ConfigurableKeys: configurableKeys,
		Upgrades:         upgrades,
	}, nil
}

type resourceFiles struct {
	resources []k8sResource
}

// unpackChart renders the chart templates like a client-side dry-run install with empty values
// (`helm template`) and returns the rendered resources of the k8s.cloudogu.com API group.
// It deliberately avoids pkg/action, which would pull in the Kubernetes client and more.
func unpackChart(helmChart *chart.Chart) (resourceFiles, error) {
	values := map[string]any{}
	if err := chartutil.ProcessDependencies(helmChart, values); err != nil {
		return resourceFiles{}, fmt.Errorf("chart dependencies processing failed: %w", err)
	}

	caps := common.DefaultCapabilities.Copy()
	if helmChart.Metadata.KubeVersion != "" && !chartutil.IsCompatibleRange(helmChart.Metadata.KubeVersion, caps.KubeVersion.String()) {
		return resourceFiles{}, fmt.Errorf("chart requires kubeVersion: %s which is incompatible with Kubernetes %s", helmChart.Metadata.KubeVersion, caps.KubeVersion.Version)
	}

	options := common.ReleaseOptions{Name: renderReleaseName, Revision: 1, IsInstall: true}
	renderValues, err := commonutil.ToRenderValues(helmChart, values, options, caps)
	if err != nil {
		return resourceFiles{}, err
	}

	// The context only reaches the template function lookup, which is unavailable without a cluster client.
	files, err := engine.Engine{}.RenderWithContext(context.Background(), helmChart, renderValues)
	if err != nil {
		return resourceFiles{}, err
	}
	for name := range files {
		if strings.HasSuffix(name, notesFileSuffix) {
			delete(files, name)
		}
	}

	// Splits documents, drops partials, empty files and hooks, and sorts in install order.
	_, manifests, err := releaseutil.SortManifests(files, nil, releaseutil.InstallOrder)
	if err != nil {
		return resourceFiles{}, err
	}
	return parseManifests(manifests), nil
}

func parseManifests(manifests []releaseutil.Manifest) resourceFiles {
	var resources []k8sResource
	for _, manifest := range manifests {
		resource := k8sResource{}
		if err := yaml.Unmarshal([]byte(manifest.Content), &resource); err != nil {
			continue
		}
		// only regard our own resources
		if strings.HasPrefix(resource.ApiVersion, doguApiPrefix) {
			resources = append(resources, resource)
		}
	}
	return resourceFiles{resources: resources}
}

type mirrorPatchValues struct {
	Images map[string]string `yaml:"images"`
}

type mirrorPatch struct {
	ApiVersion string            `yaml:"apiVersion"`
	Values     mirrorPatchValues `yaml:"values"`
}

type valuesMetadata struct {
	ApiVersion string         `yaml:"apiVersion"`
	MetaValues map[string]any `yaml:"metavalues"`
}

type doguUpgrade struct {
	From        string `yaml:"from"`
	To          string `yaml:"to"`
	IsMigration bool   `yaml:"isMigration"`
	// additional fields helmTimeOut and scaleSelectors are not needed here
}

type doguUpgrades struct {
	Upgrades []doguUpgrade `yaml:"upgrades"`
}

type k8sResource struct {
	ApiVersion string         `yaml:"apiVersion"`
	Kind       string         `yaml:"kind"`
	Metadata   map[string]any `yaml:"metadata"`
	Spec       map[string]any `yaml:"spec"`
}

func findCategories(files resourceFiles) ([]string, error) {
	var categories []string
	for _, warp := range files.findResources(warpMenuEntryKind) {
		category, err := warp.readSpecString("category")
		if err != nil {
			return nil, err
		}
		categories = append(categories, category)
	}
	return categories, nil
}

func findApplications(annotations map[string]string) []doguv3.ApplicationVersion {
	var appVersions []doguv3.ApplicationVersion
	for name, value := range annotations {
		if appName, found := strings.CutPrefix(name, appVersionAnnotationPrefix); found {
			appVersions = append(appVersions, doguv3.ApplicationVersion{Name: appName, Version: value})
		}
	}
	slices.SortFunc(appVersions, func(a, b doguv3.ApplicationVersion) int {
		return cmp.Compare(a.Name, b.Name)
	})
	return appVersions
}

func findImages(helmChart *chart.Chart) ([]string, error) {
	patch := &mirrorPatch{}

	patchFile := mirrorPatchTemplateFile
	found, err := readYaml(helmChart, patchFile, patch)

	// Deprecated: fallback to the legacy patch template. Remove this block once all dogu charts ship mirror-patch-tpl.yaml.
	if !found {
		patchFile = legacyChartPatchTemplateFile
		found, err = readYaml(helmChart, patchFile, patch)
	}

	if !found {
		return nil, fmt.Errorf("%s is missing", mirrorPatchTemplateFile)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", patchFile, err)
	}

	return patch.images()
}

func (patch *mirrorPatch) images() ([]string, error) {
	imagesMap := patch.Values.Images
	if imagesMap == nil {
		return nil, fmt.Errorf(".values.images is empty")
	}
	return slices.Sorted(maps.Values(imagesMap)), nil
}

func findDoguAPIs(resources resourceFiles) []string {
	var apis []string
	for _, res := range resources.resources {
		if strings.HasPrefix(res.ApiVersion, doguApiPrefix) {
			apis = append(apis, res.Kind+"."+res.ApiVersion)
		}
	}
	return apis
}

func findServiceAccounts(resources resourceFiles) (doguv3.ServiceAccounts, error) {
	serviceAccounts := doguv3.ServiceAccounts{}
	for _, prod := range resources.findResources(serviceAccountProducerKind) {
		prodType, err := prod.readSpecString("producer")
		if err != nil {
			return serviceAccounts, err
		}
		serviceAccounts.Producers = append(serviceAccounts.Producers, doguv3.ServiceAccountProducer{Type: prodType})
	}

	for _, req := range resources.findResources(serviceAccountRequestKind) {
		reqType, err := req.readSpecString("producer")
		if err != nil {
			return serviceAccounts, err
		}
		optional, err := req.readSpecBool("optional")
		if err != nil {
			return serviceAccounts, err
		}
		serviceAccounts.Requests = append(serviceAccounts.Requests, doguv3.ServiceAccountRequest{
			Type:     reqType,
			Optional: optional,
		})
	}
	return serviceAccounts, nil
}

func findExposedPorts(resources resourceFiles) ([]doguv3.ExposedPort, error) {
	var exposedPorts []doguv3.ExposedPort
	for _, exp := range resources.findResources(expositionKind) {
		for _, protocol := range []string{"http", "tcp", "udp"} {
			ports, err := buildExposedPorts(exp, protocol)
			if err != nil {
				return nil, err
			}
			exposedPorts = append(exposedPorts, ports...)
		}
	}
	return exposedPorts, nil
}

func buildExposedPorts(exposition k8sResource, protocol string) ([]doguv3.ExposedPort, error) {
	expList, err := exposition.readSpecMapList(protocol)
	if err != nil {
		return nil, err
	}
	var exposedPorts []doguv3.ExposedPort
	for i, exp := range expList {
		port, ok := exp["port"].(int)
		if !ok {
			return nil, fmt.Errorf("spec.%s[%d].port in resource %s is not an integer: %s", protocol, i, exposition.Name(), exp["port"])
		}
		exposedPorts = append(exposedPorts, doguv3.ExposedPort{
			Protocol: protocol,
			Port:     port,
		})
	}
	return exposedPorts, nil
}

func findConfigurableKeys(helmChart *chart.Chart) ([]string, error) {
	values := &valuesMetadata{}
	_, err := readYaml(helmChart, valuesMetadataFile, values)
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(values.MetaValues)), nil
}

func findUpgrades(helmChart *chart.Chart) ([]doguv3.Upgrade, error) {
	upgrades := &doguUpgrades{}
	_, err := readYaml(helmChart, doguUpgradesFile, upgrades)
	if err != nil {
		return nil, err
	}
	return upgrades.toDoguV3Upgrades(), nil
}

func (u doguUpgrades) toDoguV3Upgrades() []doguv3.Upgrade {
	upgrades := make([]doguv3.Upgrade, len(u.Upgrades))
	for i, u := range u.Upgrades {
		upgrades[i] = doguv3.Upgrade{From: u.From, To: u.To, IsMigration: u.IsMigration}
	}
	return upgrades
}

func readYaml(helmChart *chart.Chart, filename string, target any) (bool, error) {
	data, found := readFile(helmChart, filename)
	if !found {
		return false, nil
	}
	return true, yaml.Unmarshal(data, target)
}

func readFile(helmChart *chart.Chart, filename string) ([]byte, bool) {
	for _, file := range helmChart.Files {
		if file.Name == filename {
			return file.Data, true
		}
	}
	return nil, false
}

func (r *resourceFiles) findResources(kind string) []k8sResource {
	var found []k8sResource
	for _, resource := range r.resources {
		if resource.Kind == kind {
			found = append(found, resource)
		}
	}
	return found
}

func (r k8sResource) Name() string {
	name, ok := r.Metadata["name"].(string)
	if !ok {
		return r.Kind + "/nameless"
	}
	return r.Kind + "/" + name
}

func (r k8sResource) readSpecString(name string) (string, error) {
	value, ok := r.Spec[name].(string)
	if !ok {
		return "", fmt.Errorf("invalid entry for spec.%s in resource %s", name, r.Name())
	}
	return value, nil
}

func (r k8sResource) readSpecBool(name string) (bool, error) {
	value, ok := r.Spec[name].(bool)
	if !ok {
		return false, fmt.Errorf("invalid bool entry for spec.%s in resource %s", name, r.Name())
	}
	return value, nil
}

func (r k8sResource) readSpecMapList(name string) ([]map[string]any, error) {
	rawList := r.Spec[name]
	if rawList == nil {
		return nil, nil
	}
	list, ok := rawList.([]any)
	if !ok {
		return []map[string]any{}, fmt.Errorf("invalid entry for spec.%s in resource %s", name, r.Name())
	}
	mapList := make([]map[string]any, len(list))
	for i, m := range list {
		mapList[i], ok = m.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid entry for spec.%s at index %d in resource %s", name, i, r.Name())
		}
	}
	return mapList, nil
}
