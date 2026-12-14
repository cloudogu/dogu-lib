package doguv3_test

import (
	"encoding/json"
	"testing"

	"github.com/cloudogu/dogu-lib/doguv3"
	"github.com/cloudogu/dogu-lib/doguv3/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const completeDescriptor = `{
	"DoguNamespace": "official",
	"Name": "redmine",
	"Version": "0.0.1",
	"AppVersion": "6.1.2",
	"PublishedAt": "2026-05-06T09:57:04.927Z",
	"DisplayName": "Redmine",
	"Description": "Project management and issue tracking",
	"Categories": ["Development Apps"],
	"Tags": ["pm", "projectmanagement", "issue", "task"],
	"Logo": "https://cloudogu.com/images/dogus/redmine.png",
	"URL": "https://cloudogu.com/ecosystem",
	"Chart": "oci://registry.cloudogu.com/official/dogu/v3/charts/redmine",
	"Applications": [
		{"Name": "redmine", "Version": "6.1.2"},
		{"Name": "postgresql", "Version": "16.8"}
	],
	"Images": [
		"registry.cloudogu.com/official/dogu/v3/images/redmine:6.1.2-45.7.0",
		"docker.io/postgres:16.8"
	],
	"DoguApis": [
		"ServiceAccountRequest.k8s.cloudogu.com/v1",
		"ServiceAccountProducer.k8s.cloudogu.com/v1",
		"Exposition.k8s.cloudogu.com/v1",
		"ConfigValidation.dogu-validation.cloudogu.com/v1",
		"UpgradePath.dogu-migration.cloudogu.com/v1"
	],
	"ServiceAccounts": {
		"Requests": [{"Type": "nexus", "Optional": true}],
		"Producers": [{"Type": "redmine"}]
	},
	"ExposedPorts": [{"Protocol": "tcp", "Port": 3000}],
	"ConfigurableKeys": ["logging/root"],
	"Upgrades": [{"From": ">=44.0.0 <45.0.0", "To": "45.7.0", "IsMigration": true}]
}`

func TestParse(t *testing.T) {
	t.Run("parses a complete descriptor", func(t *testing.T) {
		dogu, err := doguv3.Parse(completeDescriptor)

		require.NoError(t, err)
		assert.Equal(t, testutil.CreateTestDoguV3(), dogu)
	})

	t.Run("parses a marshalled descriptor into an equal dogu", func(t *testing.T) {
		original := testutil.CreateTestDoguV3()
		marshalled, err := json.Marshal(original)
		require.NoError(t, err)

		dogu, err := doguv3.Parse(string(marshalled))

		require.NoError(t, err)
		assert.Equal(t, original, dogu)
	})

	t.Run("fails on an empty descriptor", func(t *testing.T) {
		dogu, err := doguv3.Parse("")

		assert.Nil(t, dogu)
		assert.EqualError(t, err, "dogu descriptor is empty")
	})

	t.Run("fails on a whitespace-only descriptor", func(t *testing.T) {
		dogu, err := doguv3.Parse(" \n\t ")

		assert.Nil(t, dogu)
		assert.EqualError(t, err, "dogu descriptor is empty")
	})

	t.Run("fails on invalid json", func(t *testing.T) {
		dogu, err := doguv3.Parse(`{"Name": "redmine"`)

		assert.Nil(t, dogu)
		assert.ErrorContains(t, err, "failed to parse dogu descriptor")
	})

	t.Run("ignores unknown fields", func(t *testing.T) {
		dogu, err := doguv3.Parse(`{"Name": "redmine", "FieldFromTheFuture": 42}`)

		require.NoError(t, err)
		assert.Equal(t, &doguv3.Descriptor{Name: "redmine"}, dogu)
	})
}
