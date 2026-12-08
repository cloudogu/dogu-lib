package descriptor

import (
	_ "embed"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
	"helm.sh/helm/v4/pkg/chart/common"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/chart/v2/loader"

	"github.com/cloudogu/dogu-lib/doguv3"
)

//go:embed "testdata/dogu-values-metadata.yaml"
var metadata []byte

//go:embed "testdata/warp.yaml"
var warpMenuEntry []byte

func readArchive(t *testing.T, name string) []byte {
	t.Helper()
	archive, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	return archive
}

func TestFromChartArchive(t *testing.T) {
	src := Source{DoguNamespace: "namespace", ChartURL: "url://"}

	t.Run("empty archive", func(t *testing.T) {
		_, err := FromChartArchive(nil, src)
		assert.ErrorContains(t, err, "failed to load chart archive of url://")
	})
	t.Run("no tar/gz", func(t *testing.T) {
		_, err := FromChartArchive(readArchive(t, "not-a-chart"), src)
		assert.ErrorContains(t, err, "failed to load chart archive of url://")
	})
	t.Run("no helm chart", func(t *testing.T) {
		_, err := FromChartArchive(readArchive(t, "broken-chart.tgz"), src)
		assert.ErrorContains(t, err, "failed to load chart archive of url://")
		assert.ErrorContains(t, err, "validation: chart.metadata.name is required")
	})
	t.Run("no mirror-patch-tpl", func(t *testing.T) {
		_, err := FromChartArchive(readArchive(t, "scm-without-patch-tpl.tgz"), src)
		assert.ErrorContains(t, err, "failed to find images for chart url://")
		assert.ErrorContains(t, err, "mirror-patch-tpl.yaml is missing")
	})
	t.Run("no dogu v3 annotation", func(t *testing.T) {
		_, err := FromChartArchive(readArchive(t, "no-dogu-v3.tgz"), src)
		assert.ErrorContains(t, err, "the Helm chart url:// is no v3 Dogu - reported API version is ")
	})
	t.Run("broken values-metadata", func(t *testing.T) {
		_, err := FromChartArchive(readArchive(t, "broken-values-metadata.tgz"), src)
		assert.ErrorContains(t, err, "failed to parse dogu-values-metadata.yaml of chart url://")
		assert.ErrorContains(t, err, "mapping key \"debug\" already defined")
	})
	t.Run("broken upgrades", func(t *testing.T) {
		_, err := FromChartArchive(readArchive(t, "broken-upgrades.tgz"), src)
		assert.ErrorContains(t, err, "failed to parse dogu-upgrade.yaml of chart url://")
		assert.ErrorContains(t, err, "cannot unmarshal !!int `25` into bool")
	})
	t.Run("broken warp menu", func(t *testing.T) {
		_, err := FromChartArchive(readArchive(t, "broken-warp-menu.tgz"), src)
		assert.ErrorContains(t, err, "failed to retrieve categories of chart url://")
		assert.ErrorContains(t, err, "invalid entry for spec.category in resource WarpMenuEntry/scm")
	})
	t.Run("broken service account producer", func(t *testing.T) {
		_, err := FromChartArchive(readArchive(t, "broken-sapr.tgz"), src)
		assert.ErrorContains(t, err, "failed to retrieve service accounts of chart url://")
		assert.ErrorContains(t, err, "invalid entry for spec.producer in resource ServiceAccountProducer/scm")
	})
	t.Run("broken exposition", func(t *testing.T) {
		_, err := FromChartArchive(readArchive(t, "broken-exposition.tgz"), src)
		assert.ErrorContains(t, err, "failed to retrieve exposed ports of chart url://")
		assert.ErrorContains(t, err, "spec.tcp[0].port in resource Exposition/scm is not an integer")
	})
	t.Run("repeated calls yield byte-identical JSON", func(t *testing.T) {
		for _, archive := range []string{"scm-0.0.1.tgz", "baseline-0.0.1.tgz"} {
			first := marshal(t, archive, src)
			for range 20 {
				assert.Equal(t, first, marshal(t, archive, src), archive)
			}
		}
	})
	t.Run("valid dogu helm chart", func(t *testing.T) {
		creationTime, err := time.Parse(time.RFC3339, "2026-09-04T09:30:50+02:00")
		require.NoError(t, err)
		src := Source{
			DoguNamespace: "namespace",
			ChartURL:      "oci://staging-registry.cloudogu.com/testing/dogu/v3/charts/scm",
			PublishedAt:   creationTime,
		}

		dogu, err := FromChartArchive(readArchive(t, "scm-0.0.1.tgz"), src)

		require.NoError(t, err)
		assert.Equal(t, "namespace", dogu.DoguNamespace)
		assert.Equal(t, "scm", dogu.Name)
		assert.Equal(t, "0.0.1", dogu.Version)
		assert.Equal(t, "3.11.10-1", dogu.AppVersion)
		assert.Equal(t, creationTime, dogu.PublishedAt)
		assert.Equal(t, "", dogu.DisplayName) // optional display name is not set for scm-0.0.1
		assert.Equal(t, []string{"Development Apps"}, dogu.Categories)
		assert.Empty(t, dogu.Tags) // no tags/keywords set for scm-0.0.1
		assert.Equal(t, "https://cloudogu.com/images/dogus/scm-manager.png", dogu.Logo)
		assert.Equal(t, "", dogu.URL) // no homepage set for scm-0.0.1
		assert.Equal(t, src.ChartURL, dogu.Chart)
		assert.Equal(t, []doguv3.ApplicationVersion{{Name: "gotenberg", Version: "8.34.0"}}, dogu.Applications)
		assert.Equal(t, []string{
			"docker.io/gotenberg/gotenberg:8.34.0",
			"registry.cloudogu.com/k8s/service-account-producer-sidecar:0.1.2",
			"registry.cloudogu.com/official/scm:3.11.10-1",
		}, dogu.Images)
		assert.Equal(t, []string{
			"AuthRegistration.k8s.cloudogu.com/v1",
			"Exposition.k8s.cloudogu.com/v1",
			"ServiceAccountProducer.k8s.cloudogu.com/v2",
			"WarpMenuEntry.k8s.cloudogu.com/v1",
		}, dogu.DoguApis)
		assert.Equal(t, doguv3.ServiceAccounts{
			Producers: []doguv3.ServiceAccountProducer{{Type: "scm"}},
		}, dogu.ServiceAccounts)
		assert.Equal(t, []doguv3.ExposedPort{
			{Protocol: "http", Port: 8080},
			{Protocol: "tcp", Port: 2222},
		}, dogu.ExposedPorts)
		assert.Equal(t, []string{"mainLogLevel"}, dogu.ConfigurableKeys)
		assert.Equal(t, []doguv3.Upgrade{
			{From: ">=1.0.0 <=1.7.0", To: "1.8.0", IsMigration: false},
			{From: ">=1.8.0 <2.0.0", To: "2.0.0", IsMigration: true},
		}, dogu.Upgrades)
	})
}

func marshal(t *testing.T, archive string, src Source) string {
	t.Helper()
	dogu, err := FromChartArchive(readArchive(t, archive), src)
	require.NoError(t, err)
	data, err := json.Marshal(dogu)
	require.NoError(t, err)
	return string(data)
}

func TestFindImages(t *testing.T) {
	t.Run("read images from mirror-patch-tpl", func(t *testing.T) {
		chart, err := loader.Load("testdata/scm-mirror-patch-0.0.1.tgz")
		require.NoError(t, err)

		images, err := findImages(chart)
		assert.NoError(t, err)
		assert.Equal(t, []string{
			"docker.io/gotenberg/gotenberg:8.34.0",
			"registry.cloudogu.com/k8s/service-account-producer-sidecar:0.1.2",
			"registry.cloudogu.com/official/scm:3.11.10-1",
		}, images)
	})

	t.Run("mirror-patch-tpl is preferred over legacy chart-patch-tpl", func(t *testing.T) {
		chart, err := loader.Load("testdata/scm-both-patch-tpl-0.0.1.tgz")
		require.NoError(t, err)

		images, err := findImages(chart)
		assert.NoError(t, err)
		assert.Contains(t, images, "registry.cloudogu.com/official/scm:3.11.11-1")
		assert.NotContains(t, images, "registry.cloudogu.com/official/scm:3.11.10-1")
	})

	t.Run("legacy: fall back to chart-patch-tpl", func(t *testing.T) {
		chart, err := loader.Load("testdata/scm-0.0.1.tgz")
		require.NoError(t, err)

		images, err := findImages(chart)
		assert.NoError(t, err)
		assert.Contains(t, images, "registry.cloudogu.com/official/scm:3.11.10-1")
	})
}

func TestUnpackChart(t *testing.T) {
	t.Run("unpack scm manager chart", func(t *testing.T) {
		chart, err := loader.Load("testdata/scm-0.0.1.tgz")
		require.NoError(t, err)
		resourceFiles, err := unpackChart(chart)
		assert.NoError(t, err)
		assert.NotEmpty(t, resourceFiles)
		assert.Equal(t, 4, len(resourceFiles.resources))
		assert.NotEmpty(t, resourceFiles.findResources("AuthRegistration"))
		assert.NotEmpty(t, resourceFiles.findResources("Exposition"))
		assert.NotEmpty(t, resourceFiles.findResources("ServiceAccountProducer"))
		assert.NotEmpty(t, resourceFiles.findResources("WarpMenuEntry"))
	})
}

func TestChartPatchImages(t *testing.T) {
	tests := []struct {
		name       string
		valuesYaml string
		images     []string
		error      string
	}{
		{
			name:       "empty values",
			valuesYaml: "",
			images:     []string{},
			error:      ".values.images is empty",
		},
		{
			name:       "no images",
			valuesYaml: "images:",
			images:     []string{},
			error:      ".values.images is empty",
		},
		{
			name:       "one image",
			valuesYaml: "images:\n  one: image:1",
			images:     []string{"image:1"},
			error:      "",
		},
		{
			name:       "two images",
			valuesYaml: "images:\n  one: image:2\n  two: image:1",
			images:     []string{"image:1", "image:2"},
			error:      "",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			values := mirrorPatchValues{}
			err := yaml.Unmarshal([]byte(test.valuesYaml), &values)
			assert.NoError(t, err)
			patch := mirrorPatch{Values: values}
			images, err := patch.images()
			if test.error == "" {
				assert.NoError(t, err)
				assert.Equal(t, test.images, images)
			} else {
				assert.ErrorContains(t, err, test.error)
			}
		})
	}
}

func TestFindApplications(t *testing.T) {
	applications := findApplications(map[string]string{
		"dogu.cloudogu.com/application.zeta":  "1.0.0",
		"dogu.cloudogu.com/display-name":      "SCM-Manager",
		"dogu.cloudogu.com/application.alpha": "2.0.0",
		"dogu.cloudogu.com/application.mid":   "3.0.0",
	})

	assert.Equal(t, []doguv3.ApplicationVersion{
		{Name: "alpha", Version: "2.0.0"},
		{Name: "mid", Version: "3.0.0"},
		{Name: "zeta", Version: "1.0.0"},
	}, applications)
}

func TestFindConfigurableKeys(t *testing.T) {
	helmChart := &chart.Chart{Files: []*common.File{{
		Name: valuesMetadataFile,
		Data: []byte("apiVersion: v1\nmetavalues:\n  zeta: {}\n  alpha: {}\n  mid: {}\n"),
	}}}

	keys, err := findConfigurableKeys(helmChart)

	require.NoError(t, err)
	assert.Equal(t, []string{"alpha", "mid", "zeta"}, keys)
}

func TestValuesMetadata(t *testing.T) {
	t.Run("read empty values-metadata", func(t *testing.T) {
		values := valuesMetadata{}
		err := yaml.Unmarshal([]byte{}, &values)
		assert.NoError(t, err)
		assert.Empty(t, values)
	})
	t.Run("read empty metavalues", func(t *testing.T) {
		values := valuesMetadata{}
		err := yaml.Unmarshal([]byte("apiVersion: v1\nmetavalues:"), &values)
		assert.NoError(t, err)
		assert.Equal(t, "v1", values.ApiVersion)
		assert.Empty(t, values.MetaValues)
	})
	t.Run("read values-metadata", func(t *testing.T) {
		values := valuesMetadata{}
		err := yaml.Unmarshal(metadata, &values)
		assert.NoError(t, err)
		assert.Equal(t, "v1", values.ApiVersion)
		assert.NotEmpty(t, values.MetaValues)
		assert.NotEmpty(t, values.MetaValues["mainLogLevel"])
	})
}

func TestK8sResource(t *testing.T) {
	t.Run("read empty resource", func(t *testing.T) {
		resource := k8sResource{}
		err := yaml.Unmarshal([]byte{}, &resource)
		assert.NoError(t, err)
		assert.Empty(t, resource)
	})
	t.Run("read version and kind", func(t *testing.T) {
		resource := k8sResource{}
		err := yaml.Unmarshal([]byte("apiVersion: v1\nkind: ConfigMap"), &resource)
		assert.NoError(t, err)
		assert.Equal(t, "v1", resource.ApiVersion)
		assert.Equal(t, "ConfigMap", resource.Kind)
	})
	t.Run("read warp resource", func(t *testing.T) {
		resource := k8sResource{}
		err := yaml.Unmarshal(warpMenuEntry, &resource)
		assert.NoError(t, err)
		assert.Equal(t, "k8s.cloudogu.com/v1", resource.ApiVersion)
		assert.Equal(t, "WarpMenuEntry", resource.Kind)
		assert.NotEmpty(t, resource.Metadata)
		assert.NotEmpty(t, resource.Spec)
		assert.Equal(t, "Development Apps", resource.Spec["category"])
	})
}

func TestFindServiceAccounts(t *testing.T) {
	t.Run("empty resources", func(t *testing.T) {
		accounts, err := findServiceAccounts(newResourceFiles("testdata", []string{}))
		assert.NoError(t, err)
		assert.Empty(t, accounts)
	})
	t.Run("with request", func(t *testing.T) {
		accounts, err := findServiceAccounts(newResourceFiles("testdata", []string{"service-account-request-to-scm.yaml"}))
		assert.NoError(t, err)
		assert.NotEmpty(t, accounts)
		assert.Empty(t, accounts.Producers)
		assert.Equal(t, 1, len(accounts.Requests))
		assert.Equal(t, doguv3.ServiceAccountRequest{
			Type:     "scm",
			Optional: false,
		}, accounts.Requests[0])
	})
}

func TestFindExpositions(t *testing.T) {
	t.Run("empty resources", func(t *testing.T) {
		exposedPorts, err := findExposedPorts(newResourceFiles("testdata", []string{}))
		assert.NoError(t, err)
		assert.Empty(t, exposedPorts)
	})
	t.Run("with request", func(t *testing.T) {
		exposedPorts, err := findExposedPorts(newResourceFiles("testdata", []string{"exposition.yaml"}))
		assert.NoError(t, err)
		assert.NotEmpty(t, exposedPorts)
		assert.Equal(t, []doguv3.ExposedPort{
			{
				Protocol: "http",
				Port:     8080,
			},
			{
				Protocol: "http",
				Port:     8088,
			},
			{
				Protocol: "tcp",
				Port:     2222,
			},
		}, exposedPorts)
	})
}

func newResourceFiles(baseDir string, files []string) resourceFiles {
	var resources []k8sResource
	for _, file := range files {
		resource := k8sResource{}
		bytes, err := os.ReadFile(baseDir + "/" + file)
		if err != nil {
			continue
		}
		err = yaml.Unmarshal(bytes, &resource)
		if err != nil {
			continue
		}
		resources = append(resources, resource)
	}
	return resourceFiles{
		resources: resources,
	}
}
