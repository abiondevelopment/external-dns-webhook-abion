package dnsprovider

import (
	"context"
	"testing"

	"github.com/abiondevelopment/abion-go/abion"
	"github.com/abiondevelopment/external-dns-webhook-abion/webhook/configuration"
	"github.com/stretchr/testify/assert"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/plan"
	"sigs.k8s.io/external-dns/provider"
)

type zonesResponse struct {
	*abion.APIResponse[[]abion.Zone]
	err error
}
type zoneResponse struct {
	*abion.APIResponse[*abion.Zone]
	err error
}

type patchZoneResponse struct {
	*abion.APIResponse[*abion.Zone]
	err error
}

type mockClient struct {
	getZones  zonesResponse
	getZone   zoneResponse
	patchZone patchZoneResponse
	// patchRequests collects the requests sent to PatchZone, if set
	patchRequests *[]abion.ZoneRequest
}

func (c mockClient) GetZones(ctx context.Context, page *abion.PaginationRequest) (*abion.APIResponse[[]abion.Zone], error) {
	r := c.getZones
	return r.APIResponse, r.err
}

func (c mockClient) GetZone(ctx context.Context, name string) (*abion.APIResponse[*abion.Zone], error) {
	r := c.getZone
	return r.APIResponse, r.err
}

func (c mockClient) PatchZone(ctx context.Context, name string, patch abion.ZoneRequest) (*abion.APIResponse[*abion.Zone], error) {
	if c.patchRequests != nil {
		*c.patchRequests = append(*c.patchRequests, patch)
	}
	r := c.patchZone
	return r.APIResponse, r.err
}

// checkError checks if an error is thrown when expected.
func checkError(t *testing.T, err error, errExp bool) {
	isErr := err != nil
	if (isErr && !errExp) || (!isErr && errExp) {
		t.Fail()
	}
}

func Test_Records(t *testing.T) {
	type testCase struct {
		name     string
		provider AbionProvider
		expected struct {
			endpoints int
			err       bool
		}
	}

	run := func(t *testing.T, tc testCase) {
		actual, err := tc.provider.Records(context.Background())
		checkError(t, err, tc.expected.err)
		if err == nil {
			assert.Equal(t, tc.expected.endpoints, len(actual))
		}
	}

	testCases := []testCase{
		{
			name: "No records",
			provider: AbionProvider{
				Client: &mockClient{
					getZones: zonesResponse{
						APIResponse: &abion.APIResponse[[]abion.Zone]{
							Meta: &abion.Metadata{
								Pagination: &abion.Pagination{
									Offset: 0,
									Limit:  0,
									Total:  0,
								},
							},
							Data: []abion.Zone{},
						},
						err: nil,
					},
				},
			},
			expected: struct {
				endpoints int
				err       bool
			}{
				endpoints: 0,
			},
		}, {
			name: "Records returned",
			provider: AbionProvider{
				Client: &mockClient{
					getZones: zonesResponse{
						APIResponse: &abion.APIResponse[[]abion.Zone]{
							Meta: &abion.Metadata{
								Pagination: &abion.Pagination{
									Offset: 0,
									Limit:  1,
									Total:  1,
								},
							},
							Data: []abion.Zone{
								{
									Type: "zone",
									ID:   "abion.test",
								},
							},
						},
						err: nil,
					},
					getZone: zoneResponse{
						APIResponse: &abion.APIResponse[*abion.Zone]{
							Data: &abion.Zone{
								Type: "zone",
								ID:   "abion.test",
								Attributes: abion.Attributes{
									Records: map[string]map[string][]abion.Record{
										"@": {
											"A": {
												{
													TTL:  new(3600),
													Data: "172.16.0.0",
												},
											},
										},
										"www": {
											"A": {
												{
													TTL:  new(3600),
													Data: "172.16.0.1",
												},
											},
										},
									},
								},
							},
						},
						err: nil,
					},
				},
			},
			expected: struct {
				endpoints int
				err       bool
			}{
				endpoints: 2,
			},
		}, {
			name: "zones error",
			provider: AbionProvider{
				Client: &mockClient{
					getZones: zonesResponse{
						err: &abion.Error{
							Status:  503,
							Message: "Service Unavailable",
						},
					},
				},
			},
			expected: struct {
				endpoints int
				err       bool
			}{
				endpoints: 0,
				err:       true,
			},
		}, {
			name: "zone error",
			provider: AbionProvider{
				Client: &mockClient{
					getZones: zonesResponse{
						APIResponse: &abion.APIResponse[[]abion.Zone]{
							Meta: &abion.Metadata{
								Pagination: &abion.Pagination{
									Offset: 0,
									Limit:  1,
									Total:  1,
								},
							},
							Data: []abion.Zone{
								{
									Type: "zone",
									ID:   "abion.test",
								},
							},
						},
						err: nil,
					},
					getZone: zoneResponse{
						err: &abion.Error{
							Status:  503,
							Message: "Service Unavailable",
						},
					},
				},
			},
			expected: struct {
				endpoints int
				err       bool
			}{
				endpoints: 0,
				err:       true,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			run(t, tc)
		})
	}
}

func Test_Records_GroupsValuesByNameAndType(t *testing.T) {
	p := AbionProvider{
		zoneFilter: []string{"abion.test"},
		Client: &mockClient{
			getZone: zoneResponse{
				APIResponse: &abion.APIResponse[*abion.Zone]{
					Data: &abion.Zone{
						ID: "abion.test",
						Attributes: abion.Attributes{
							Records: map[string]map[string][]abion.Record{
								"www": {
									"A": {
										{TTL: new(3600), Data: "1.1.1.1"},
										{TTL: new(3600), Data: "2.2.2.2"},
									},
									"AAAA": {
										{TTL: new(3600), Data: "::1"},
										{TTL: new(300), Data: "::2"},
									},
									"TXT": {
										{Data: "v=spf1 -all"},
										{Data: "\"heritage=external-dns,external-dns/owner=default\""},
										{Data: "google-site-verification=abc"},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	actual, err := p.Records(context.Background())

	assert.NoError(t, err)
	assert.ElementsMatch(t, []*endpoint.Endpoint{
		endpoint.NewEndpointWithTTL("www.abion.test", "A", 3600, "1.1.1.1", "2.2.2.2"),
		// different TTLs are reported as not set
		endpoint.NewEndpoint("www.abion.test", "AAAA", "::1", "::2"),
		// ownership TXT values stay separate, the external-dns registry only reads the first target of a TXT endpoint
		endpoint.NewEndpoint("www.abion.test", "TXT", "v=spf1 -all", "google-site-verification=abc"),
		endpoint.NewEndpoint("www.abion.test", "TXT", "\"heritage=external-dns,external-dns/owner=default\""),
	}, actual)
}

// Test_Records_Plan runs the records through the external-dns planner, which keeps only one current endpoint
// per name and type, to check that records in sync give no changes.
func Test_Records_Plan(t *testing.T) {
	type testCase struct {
		name            string
		records         map[string]map[string][]abion.Record
		desired         []*endpoint.Endpoint
		expectedUpdates int
	}

	testCases := []testCase{
		{
			name: "records in sync give no changes",
			records: map[string]map[string][]abion.Record{
				"www": {
					"A":   {{TTL: new(3600), Data: "1.1.1.1"}, {TTL: new(3600), Data: "2.2.2.2"}},
					"TXT": {{Data: "v=spf1 -all"}, {Data: "google-site-verification=abc"}},
				},
			},
			desired: []*endpoint.Endpoint{
				endpoint.NewEndpointWithTTL("www.abion.test", "A", 3600, "1.1.1.1", "2.2.2.2"),
				endpoint.NewEndpoint("www.abion.test", "TXT", "v=spf1 -all", "google-site-verification=abc"),
			},
		},
		{
			name: "different TTLs are updated to the configured TTL",
			records: map[string]map[string][]abion.Record{
				"www": {"AAAA": {{TTL: new(300), Data: "::1"}, {TTL: new(3600), Data: "::2"}}},
			},
			desired: []*endpoint.Endpoint{
				endpoint.NewEndpointWithTTL("www.abion.test", "AAAA", 300, "::1", "::2"),
			},
			expectedUpdates: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := AbionProvider{
				zoneFilter: []string{"abion.test"},
				Client: &mockClient{
					getZone: zoneResponse{
						APIResponse: &abion.APIResponse[*abion.Zone]{
							Data: &abion.Zone{ID: "abion.test", Attributes: abion.Attributes{Records: tc.records}},
						},
					},
				},
			}
			current, err := p.Records(context.Background())
			assert.NoError(t, err)

			changes := (&plan.Plan{
				Current:        current,
				Desired:        tc.desired,
				Policies:       []plan.Policy{&plan.SyncPolicy{}},
				ManagedRecords: []string{"A", "AAAA", "TXT"},
			}).Calculate().Changes

			assert.Empty(t, changes.Create)
			assert.Empty(t, changes.Delete)
			assert.Len(t, changes.UpdateNew, tc.expectedUpdates)
		})
	}
}

func Test_endpointsByZone(t *testing.T) {
	type testCase struct {
		name             string
		provider         AbionProvider
		zoneNameIDMapper provider.ZoneIDName
		endpoints        []*endpoint.Endpoint
		expected         struct {
			keys   int
			values int
		}
	}

	run := func(t *testing.T, tc testCase) {
		actual := tc.provider.endpointsByZone(tc.zoneNameIDMapper, tc.endpoints)
		assert.Equal(t, tc.expected.keys, len(actual))

		count := 0
		for _, value := range actual {
			count = count + len(value)
		}
		assert.Equal(t, tc.expected.values, count)
	}

	testCases := []testCase{
		{
			name:             "Empty zone mapper and empty endpoints",
			provider:         AbionProvider{},
			zoneNameIDMapper: provider.ZoneIDName{},
			endpoints:        []*endpoint.Endpoint{},
			expected: struct {
				keys   int
				values int
			}{
				keys:   0,
				values: 0,
			},
		},
		{
			name:             "Empty zone mapper",
			provider:         AbionProvider{},
			zoneNameIDMapper: provider.ZoneIDName{},
			endpoints: []*endpoint.Endpoint{
				{
					DNSName: "abion.test",
				},
			},
			expected: struct {
				keys   int
				values int
			}{
				keys:   0,
				values: 0,
			},
		},
		{
			name:     "endpoint by zone",
			provider: AbionProvider{},
			zoneNameIDMapper: provider.ZoneIDName{
				"abion.test": "abion.test",
			},
			endpoints: []*endpoint.Endpoint{
				{
					DNSName: "abion.test",
				},
			},
			expected: struct {
				keys   int
				values int
			}{
				keys:   1,
				values: 1,
			},
		},
		{
			name:     "zone and subdomain grouped",
			provider: AbionProvider{},
			zoneNameIDMapper: provider.ZoneIDName{
				"abion.test": "abion.test",
			},
			endpoints: []*endpoint.Endpoint{
				{
					DNSName: "abion.test",
				},
				{
					DNSName: "www.abion.test",
				},
			},
			expected: struct {
				keys   int
				values int
			}{
				keys:   1,
				values: 2,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			run(t, tc)
		})
	}
}

func Test_populateZoneIdMapper(t *testing.T) {
	type testCase struct {
		name     string
		provider AbionProvider
		expected struct {
			dnsName string
			zoneId  string
			err     bool
		}
	}

	run := func(t *testing.T, tc testCase) {
		actual, err := tc.provider.populateZoneIdMapper(context.Background())
		checkError(t, err, tc.expected.err)
		if err == nil {
			id, _ := actual.FindZone(tc.expected.dnsName)
			assert.Equal(t, tc.expected.zoneId, id)
		}
	}

	testCases := []testCase{
		{
			name: "No records",
			provider: AbionProvider{
				Client: &mockClient{
					getZones: zonesResponse{
						APIResponse: &abion.APIResponse[[]abion.Zone]{
							Meta: &abion.Metadata{
								Pagination: &abion.Pagination{
									Offset: 0,
									Limit:  0,
									Total:  0,
								},
							},
							Data: []abion.Zone{},
						},
						err: nil,
					},
				},
			},
			expected: struct {
				dnsName string
				zoneId  string
				err     bool
			}{
				dnsName: "",
				zoneId:  "",
			},
		},
		{
			name: "Records returned",
			provider: AbionProvider{
				Client: &mockClient{
					getZones: zonesResponse{
						APIResponse: &abion.APIResponse[[]abion.Zone]{
							Meta: &abion.Metadata{
								Pagination: &abion.Pagination{
									Offset: 0,
									Limit:  1,
									Total:  1,
								},
							},
							Data: []abion.Zone{
								{
									Type: "zone",
									ID:   "abion.test",
								},
							},
						},
						err: nil,
					},
				},
			},
			expected: struct {
				dnsName string
				zoneId  string
				err     bool
			}{
				dnsName: "abion.test",
				zoneId:  "abion.test",
			},
		},
		{
			name: "find zone id from subdomain",
			provider: AbionProvider{
				Client: &mockClient{
					getZones: zonesResponse{
						APIResponse: &abion.APIResponse[[]abion.Zone]{
							Meta: &abion.Metadata{
								Pagination: &abion.Pagination{
									Offset: 0,
									Limit:  1,
									Total:  1,
								},
							},
							Data: []abion.Zone{
								{
									Type: "zone",
									ID:   "abion.test",
								},
							},
						},
						err: nil,
					},
				},
			},
			expected: struct {
				dnsName string
				zoneId  string
				err     bool
			}{
				dnsName: "www.abion.test",
				zoneId:  "abion.test",
			},
		},
		{
			name: "error fetching zones",
			provider: AbionProvider{
				Client: &mockClient{
					getZones: zonesResponse{
						err: &abion.Error{
							Status:  503,
							Message: "Service Unavailable",
						},
					},
				},
			},
			expected: struct {
				dnsName string
				zoneId  string
				err     bool
			}{
				err: true,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			run(t, tc)
		})
	}
}

func Test_ApplyChanges(t *testing.T) {
	heritageOwnerA := "heritage=external-dns,external-dns/owner=a"
	heritageOwnerB := "heritage=external-dns,external-dns/owner=b"

	testCases := []struct {
		name          string
		zoneRecords   map[string]map[string][]abion.Record
		changes       plan.Changes
		expectRecords map[string]map[string][]abion.Record
	}{
		{
			name:    "create on a new name",
			changes: plan.Changes{Create: []*endpoint.Endpoint{endpoint.NewEndpointWithTTL("www.abion.test", "A", 300, "1.1.1.1")}},
			expectRecords: map[string]map[string][]abion.Record{
				"www": {"A": {{Data: "1.1.1.1", TTL: new(300)}}},
			},
		},
		{
			name:        "create keeps existing values of the same name and type",
			zoneRecords: map[string]map[string][]abion.Record{"www": {"A": {{Data: "9.9.9.9"}}}},
			changes:     plan.Changes{Create: []*endpoint.Endpoint{endpoint.NewEndpoint("www.abion.test", "A", "1.1.1.1")}},
			expectRecords: map[string]map[string][]abion.Record{
				"www": {"A": {{Data: "9.9.9.9"}, {Data: "1.1.1.1"}}},
			},
		},
		{
			name:        "create of an existing value does not duplicate it",
			zoneRecords: map[string]map[string][]abion.Record{"www": {"A": {{Data: "1.1.1.1"}}}},
			changes:     plan.Changes{Create: []*endpoint.Endpoint{endpoint.NewEndpoint("www.abion.test", "A", "1.1.1.1")}},
			expectRecords: map[string]map[string][]abion.Record{
				"www": {"A": {{Data: "1.1.1.1"}}},
			},
		},
		{
			name: "several creates on the same name and type",
			changes: plan.Changes{Create: []*endpoint.Endpoint{
				endpoint.NewEndpoint("www.abion.test", "TXT", "x"),
				endpoint.NewEndpoint("www.abion.test", "TXT", "y"),
			}},
			expectRecords: map[string]map[string][]abion.Record{
				"www": {"TXT": {{Data: "x"}, {Data: "y"}}},
			},
		},
		{
			name:        "update replaces the old values",
			zoneRecords: map[string]map[string][]abion.Record{"www": {"A": {{Data: "1.1.1.1"}}}},
			changes: plan.Changes{
				UpdateOld: []*endpoint.Endpoint{endpoint.NewEndpoint("www.abion.test", "A", "1.1.1.1")},
				UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpointWithTTL("www.abion.test", "A", 600, "2.2.2.2")},
			},
			expectRecords: map[string]map[string][]abion.Record{
				"www": {"A": {{Data: "2.2.2.2", TTL: new(600)}}},
			},
		},
		{
			name:        "update only removes old values of its own name",
			zoneRecords: map[string]map[string][]abion.Record{"api": {"A": {{Data: "5.5.5.5"}}}, "www": {"A": {{Data: "1.1.1.1"}, {Data: "5.5.5.5"}}}},
			changes: plan.Changes{
				UpdateOld: []*endpoint.Endpoint{endpoint.NewEndpoint("api.abion.test", "A", "5.5.5.5"), endpoint.NewEndpoint("www.abion.test", "A", "1.1.1.1")},
				UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpoint("api.abion.test", "A", "6.6.6.6"), endpoint.NewEndpoint("www.abion.test", "A", "2.2.2.2")},
			},
			expectRecords: map[string]map[string][]abion.Record{
				"api": {"A": {{Data: "6.6.6.6"}}},
				"www": {"A": {{Data: "5.5.5.5"}, {Data: "2.2.2.2"}}},
			},
		},
		{
			name: "update of a record removed in Abion writes the new values",
			changes: plan.Changes{
				UpdateOld: []*endpoint.Endpoint{endpoint.NewEndpoint("www.abion.test", "A", "1.1.1.1")},
				UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpoint("www.abion.test", "A", "2.2.2.2")},
			},
			expectRecords: map[string]map[string][]abion.Record{
				"www": {"A": {{Data: "2.2.2.2"}}},
			},
		},
		{
			name:        "update keeps comments and TTL of values that stay",
			zoneRecords: map[string]map[string][]abion.Record{"www": {"A": {{Data: "1.1.1.1", TTL: new(300), Comments: new("lb1")}, {Data: "2.2.2.2"}}}},
			changes: plan.Changes{
				UpdateOld: []*endpoint.Endpoint{endpoint.NewEndpoint("www.abion.test", "A", "1.1.1.1", "2.2.2.2")},
				UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpoint("www.abion.test", "A", "1.1.1.1", "3.3.3.3")},
			},
			expectRecords: map[string]map[string][]abion.Record{
				"www": {"A": {{Data: "1.1.1.1", TTL: new(300), Comments: new("lb1")}, {Data: "3.3.3.3"}}},
			},
		},
		{
			name:        "update with a configured TTL overwrites the TTL but keeps comments",
			zoneRecords: map[string]map[string][]abion.Record{"www": {"A": {{Data: "1.1.1.1", TTL: new(300), Comments: new("lb1")}}}},
			changes: plan.Changes{
				UpdateOld: []*endpoint.Endpoint{endpoint.NewEndpointWithTTL("www.abion.test", "A", 300, "1.1.1.1")},
				UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpointWithTTL("www.abion.test", "A", 600, "1.1.1.1")},
			},
			expectRecords: map[string]map[string][]abion.Record{
				"www": {"A": {{Data: "1.1.1.1", TTL: new(600), Comments: new("lb1")}}},
			},
		},
		{
			name:        "update of one TXT value keeps the other TXT values",
			zoneRecords: map[string]map[string][]abion.Record{"www": {"TXT": {{Data: "v=spf1 -all"}, {Data: heritageOwnerA}}}},
			changes: plan.Changes{
				UpdateOld: []*endpoint.Endpoint{endpoint.NewEndpoint("www.abion.test", "TXT", heritageOwnerA)},
				UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpoint("www.abion.test", "TXT", heritageOwnerB)},
			},
			expectRecords: map[string]map[string][]abion.Record{
				"www": {"TXT": {{Data: "v=spf1 -all"}, {Data: heritageOwnerB}}},
			},
		},
		{
			name:        "several deletes on the same name and type",
			zoneRecords: map[string]map[string][]abion.Record{"www": {"TXT": {{Data: "a"}, {Data: "b"}, {Data: "c"}}}},
			changes: plan.Changes{Delete: []*endpoint.Endpoint{
				endpoint.NewEndpoint("www.abion.test", "TXT", "a"),
				endpoint.NewEndpoint("www.abion.test", "TXT", "b"),
			}},
			expectRecords: map[string]map[string][]abion.Record{
				"www": {"TXT": {{Data: "c"}}},
			},
		},
		{
			name:        "delete of all values sends an empty list",
			zoneRecords: map[string]map[string][]abion.Record{"www": {"A": {{Data: "1.1.1.1"}}}, "@": {"A": {{Data: "2.2.2.2"}}}},
			changes:     plan.Changes{Delete: []*endpoint.Endpoint{endpoint.NewEndpoint("www.abion.test", "A", "1.1.1.1")}},
			expectRecords: map[string]map[string][]abion.Record{
				"www": {"A": {}},
			},
		},
		{
			name:        "CNAME targets get a trailing dot",
			zoneRecords: map[string]map[string][]abion.Record{"www": {"CNAME": {{Data: "old.example.com."}}}},
			changes: plan.Changes{
				UpdateOld: []*endpoint.Endpoint{endpoint.NewEndpoint("www.abion.test", "CNAME", "old.example.com")},
				UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpoint("www.abion.test", "CNAME", "new.example.com")},
			},
			expectRecords: map[string]map[string][]abion.Record{
				"www": {"CNAME": {{Data: "new.example.com."}}},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var patchRequests []abion.ZoneRequest
			p := AbionProvider{
				zoneFilter: []string{"abion.test"},
				Client: &mockClient{
					getZone: zoneResponse{
						APIResponse: &abion.APIResponse[*abion.Zone]{
							Data: &abion.Zone{ID: "abion.test", Attributes: abion.Attributes{Records: tc.zoneRecords}},
						},
					},
					patchRequests: &patchRequests,
				},
			}

			err := p.ApplyChanges(context.Background(), &tc.changes)

			assert.NoError(t, err)
			if assert.Len(t, patchRequests, 1) {
				assert.Equal(t, tc.expectRecords, patchRequests[0].Data.Attributes.Records)
			}
		})
	}
}

func Test_ApplyChanges_Errors(t *testing.T) {
	changes := &plan.Changes{Delete: []*endpoint.Endpoint{endpoint.NewEndpoint("www.abion.test", "A", "1.1.1.1")}}
	zone := zoneResponse{APIResponse: &abion.APIResponse[*abion.Zone]{Data: &abion.Zone{ID: "abion.test"}}}
	unavailable := &abion.Error{Status: 503, Message: "Service Unavailable"}

	t.Run("error fetching zone is returned", func(t *testing.T) {
		p := AbionProvider{zoneFilter: []string{"abion.test"}, Client: &mockClient{getZone: zoneResponse{err: unavailable}}}
		assert.Error(t, p.ApplyChanges(context.Background(), changes))
	})

	t.Run("error patching zone is returned", func(t *testing.T) {
		p := AbionProvider{zoneFilter: []string{"abion.test"}, Client: &mockClient{getZone: zone, patchZone: patchZoneResponse{err: unavailable}}}
		assert.Error(t, p.ApplyChanges(context.Background(), changes))
	})

	t.Run("dry run does not patch", func(t *testing.T) {
		var patchRequests []abion.ZoneRequest
		p := AbionProvider{DryRun: true, zoneFilter: []string{"abion.test"}, Client: &mockClient{getZone: zone, patchRequests: &patchRequests}}
		assert.NoError(t, p.ApplyChanges(context.Background(), changes))
		assert.Empty(t, patchRequests)
	})

	t.Run("changes outside the managed zones are skipped", func(t *testing.T) {
		var patchRequests []abion.ZoneRequest
		p := AbionProvider{zoneFilter: []string{"abion.test"}, Client: &mockClient{getZone: zone, patchRequests: &patchRequests}}
		other := &plan.Changes{Create: []*endpoint.Endpoint{endpoint.NewEndpoint("www.other.test", "A", "1.1.1.1")}}
		assert.NoError(t, p.ApplyChanges(context.Background(), other))
		assert.Empty(t, patchRequests)
	})
}

func Test_formatTarget(t *testing.T) {
	type testCase struct {
		name     string
		provider AbionProvider
		target   string
		endpoint *endpoint.Endpoint
		expected struct {
			target string
		}
	}

	run := func(t *testing.T, tc testCase) {
		actual := tc.provider.formatTarget(tc.endpoint, tc.target)
		assert.Equal(t, tc.expected.target, actual)
	}

	testCases := []testCase{
		{
			name:     "A record targets not changed",
			provider: AbionProvider{},
			endpoint: &endpoint.Endpoint{
				RecordType: "A",
			},
			target: "172.16.0.0",
			expected: struct {
				target string
			}{
				target: "172.16.0.0",
			},
		},
		{
			name:     "CNAME record target not changed if already suffixed",
			provider: AbionProvider{},
			endpoint: &endpoint.Endpoint{
				RecordType: "CNAME",
			},
			target: "abion.test.",
			expected: struct {
				target string
			}{
				target: "abion.test.",
			},
		},
		{
			name:     "CNAME record target suffixed",
			provider: AbionProvider{},
			endpoint: &endpoint.Endpoint{
				RecordType: "CNAME",
			},
			target: "abion.test",
			expected: struct {
				target string
			}{
				target: "abion.test.",
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			run(t, tc)
		})
	}
}

func Test_getAbionDnsName(t *testing.T) {
	type testCase struct {
		name     string
		provider AbionProvider
		zoneId   string
		endpoint *endpoint.Endpoint
		expected struct {
			name string
		}
	}

	run := func(t *testing.T, tc testCase) {
		actual := tc.provider.getAbionDnsName(tc.endpoint.DNSName, tc.zoneId)
		assert.Equal(t, tc.expected.name, actual)
	}

	testCases := []testCase{
		{
			name:     "dns name same as zone id",
			provider: AbionProvider{},
			endpoint: &endpoint.Endpoint{
				DNSName: "abion.test",
			},
			zoneId: "abion.test",
			expected: struct {
				name string
			}{
				name: "@",
			},
		},
		{
			name:     "get sub domain",
			provider: AbionProvider{},
			endpoint: &endpoint.Endpoint{
				DNSName: "www.abion.test",
			},
			zoneId: "abion.test",
			expected: struct {
				name string
			}{
				name: "www",
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			run(t, tc)
		})
	}
}

func Test_NewAbionProvider_DomainFilterSplitting(t *testing.T) {
	type testCase struct {
		name                   string
		domainFilter           []string
		expectedZoneFilter     []string
		expectedDomainIncludes []string
		expectedDomainExcludes []string
	}

	testCases := []testCase{
		{
			name:                   "plain domains passed through unchanged",
			domainFilter:           []string{"example.com", "other.com"},
			expectedZoneFilter:     []string{"example.com", "other.com"},
			expectedDomainIncludes: []string{"example.com", "other.com"},
			expectedDomainExcludes: []string{},
		},
		{
			name:                   "wildcard converted to suffix for domainFilter",
			domainFilter:           []string{"*.example.com"},
			expectedZoneFilter:     []string{"*.example.com"},
			expectedDomainIncludes: []string{"sub.example.com", "deep.sub.example.com"},
			expectedDomainExcludes: []string{"example.com", "other.com"},
		},
		{
			name:                   "mixed plain and wildcard",
			domainFilter:           []string{"exact.com", "*.wild.com"},
			expectedZoneFilter:     []string{"exact.com", "*.wild.com"},
			expectedDomainIncludes: []string{"exact.com", "sub.wild.com"},
			expectedDomainExcludes: []string{"wild.com", "other.com"},
		},
		{
			name:                   "whitespace trimmed and empty entries skipped",
			domainFilter:           []string{"  example.com  ", "", "  "},
			expectedZoneFilter:     []string{"example.com"},
			expectedDomainIncludes: []string{"example.com"},
			expectedDomainExcludes: []string{},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			config := &configuration.Configuration{
				ApiKey:       "test-key",
				DomainFilter: tc.domainFilter,
			}
			p, err := NewAbionProvider(config)
			assert.NoError(t, err)
			assert.Equal(t, tc.expectedZoneFilter, p.zoneFilter)

			for _, domain := range tc.expectedDomainIncludes {
				assert.True(t, p.domainFilter.Match(domain), "domainFilter should match %s", domain)
			}
			for _, domain := range tc.expectedDomainExcludes {
				assert.False(t, p.domainFilter.Match(domain), "domainFilter should not match %s", domain)
			}
		})
	}
}

func Test_hasWildcardFilter(t *testing.T) {
	tests := []struct {
		name       string
		zoneFilter []string
		expected   bool
	}{
		{"no wildcard", []string{"example.com", "other.com"}, false},
		{"has wildcard", []string{"example.com", "*.wild.com"}, true},
		{"only wildcard", []string{"*.example.com"}, true},
		{"empty filter", []string{}, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := &AbionProvider{zoneFilter: tc.zoneFilter}
			assert.Equal(t, tc.expected, p.hasWildcardFilter())
		})
	}
}

func Test_matchesZoneFilter(t *testing.T) {
	tests := []struct {
		name       string
		zoneFilter []string
		zone       string
		expected   bool
	}{
		{"exact match", []string{"example.com"}, "example.com", true},
		{"no match", []string{"example.com"}, "other.com", false},
		{"wildcard matches subdomain", []string{"*.example.com"}, "sub.example.com", true},
		{"wildcard matches deep subdomain", []string{"*.example.com"}, "deep.sub.example.com", true},
		{"wildcard does not match root", []string{"*.example.com"}, "example.com", false},
		{"mixed filter exact match", []string{"exact.com", "*.wild.com"}, "exact.com", true},
		{"mixed filter wildcard match", []string{"exact.com", "*.wild.com"}, "sub.wild.com", true},
		{"mixed filter no match", []string{"exact.com", "*.wild.com"}, "other.com", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := &AbionProvider{zoneFilter: tc.zoneFilter}
			assert.Equal(t, tc.expected, p.matchesZoneFilter(tc.zone))
		})
	}
}

func Test_getFilteredZoneIDs(t *testing.T) {
	type testCase struct {
		name     string
		provider AbionProvider
		expected struct {
			zoneIDs []string
			err     bool
		}
	}

	testCases := []testCase{
		{
			name: "no filter returns all zones",
			provider: AbionProvider{
				Client: &mockClient{
					getZones: zonesResponse{
						APIResponse: &abion.APIResponse[[]abion.Zone]{
							Meta: &abion.Metadata{
								Pagination: &abion.Pagination{Offset: 0, Limit: 2, Total: 2},
							},
							Data: []abion.Zone{
								{ID: "a.com"}, {ID: "b.com"},
							},
						},
					},
				},
			},
			expected: struct {
				zoneIDs []string
				err     bool
			}{zoneIDs: []string{"a.com", "b.com"}},
		},
		{
			name: "plain filter returns filter directly without API call",
			provider: AbionProvider{
				zoneFilter: []string{"specific.com"},
				Client:     &mockClient{}, // no getZones configured - would panic if called incorrectly
			},
			expected: struct {
				zoneIDs []string
				err     bool
			}{zoneIDs: []string{"specific.com"}},
		},
		{
			name: "wildcard filter fetches all zones and matches",
			provider: AbionProvider{
				zoneFilter: []string{"*.example.com"},
				Client: &mockClient{
					getZones: zonesResponse{
						APIResponse: &abion.APIResponse[[]abion.Zone]{
							Meta: &abion.Metadata{
								Pagination: &abion.Pagination{Offset: 0, Limit: 3, Total: 3},
							},
							Data: []abion.Zone{
								{ID: "sub.example.com"},
								{ID: "other.com"},
								{ID: "deep.sub.example.com"},
							},
						},
					},
				},
			},
			expected: struct {
				zoneIDs []string
				err     bool
			}{zoneIDs: []string{"sub.example.com", "deep.sub.example.com"}},
		},
		{
			name: "response without pagination returns the zones of the first page",
			provider: AbionProvider{
				Client: &mockClient{
					getZones: zonesResponse{
						APIResponse: &abion.APIResponse[[]abion.Zone]{
							Data: []abion.Zone{{ID: "a.com"}},
						},
					},
				},
			},
			expected: struct {
				zoneIDs []string
				err     bool
			}{zoneIDs: []string{"a.com"}},
		},
		{
			name: "empty page stops paging even when total is higher",
			provider: AbionProvider{
				Client: &mockClient{
					getZones: zonesResponse{
						APIResponse: &abion.APIResponse[[]abion.Zone]{
							Meta: &abion.Metadata{
								Pagination: &abion.Pagination{Offset: 0, Limit: 10, Total: 5},
							},
							Data: []abion.Zone{},
						},
					},
				},
			},
			expected: struct {
				zoneIDs []string
				err     bool
			}{zoneIDs: nil},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			actual, err := tc.provider.getFilteredZoneIDs(context.Background())
			checkError(t, err, tc.expected.err)
			if err == nil {
				assert.Equal(t, tc.expected.zoneIDs, actual)
			}
		})
	}
}

func Test_getExternalDnsDnsName(t *testing.T) {
	type testCase struct {
		name         string
		provider     AbionProvider
		zoneId       string
		abionDnsName string
		expected     struct {
			name string
		}
	}

	run := func(t *testing.T, tc testCase) {
		actual := tc.provider.getExternalDnsDnsName(tc.abionDnsName, tc.zoneId)
		assert.Equal(t, tc.expected.name, actual)
	}

	testCases := []testCase{
		{
			name:         "from root abion dns name",
			provider:     AbionProvider{},
			abionDnsName: "@",
			zoneId:       "abion.test",
			expected: struct {
				name string
			}{
				name: "abion.test",
			},
		},
		{
			name:         "from sub abion dns name",
			provider:     AbionProvider{},
			abionDnsName: "www",
			zoneId:       "abion.test",
			expected: struct {
				name string
			}{
				name: "www.abion.test",
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			run(t, tc)
		})
	}
}
