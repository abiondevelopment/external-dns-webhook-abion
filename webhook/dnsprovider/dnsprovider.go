package dnsprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/abiondevelopment/abion-go/abion"
	"github.com/abiondevelopment/external-dns-webhook-abion/webhook/configuration"
	log "github.com/sirupsen/logrus"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/plan"
	"sigs.k8s.io/external-dns/provider"
)

const abionApiHost = "https://api.abion.com"

type AbionClient interface {
	GetZones(ctx context.Context, page *abion.PaginationRequest) (*abion.APIResponse[[]abion.Zone], error)
	GetZone(ctx context.Context, name string) (*abion.APIResponse[*abion.Zone], error)
	PatchZone(ctx context.Context, name string, requestBody abion.ZoneRequest) (*abion.APIResponse[*abion.Zone], error)
}

type jsonValue struct{ v any }

func (j jsonValue) String() string {
	b, _ := json.Marshal(j.v)
	return string(b)
}

func (j jsonValue) MarshalJSON() ([]byte, error) {
	return json.Marshal(j.v)
}

type AbionProvider struct {
	provider.BaseProvider
	Client       AbionClient
	DryRun       bool
	domainFilter *endpoint.DomainFilter
	zoneFilter   []string
}

func NewAbionProvider(config *configuration.Configuration) (*AbionProvider, error) {
	// the client timeout is in whole seconds, round up so e.g. 500ms doesn't disable it
	timeoutSeconds := int(math.Ceil(config.ApiTimeout.Seconds()))
	client, err := abion.NewAbionClient(abionApiHost, config.ApiKey, timeoutSeconds)
	if err != nil {
		return nil, err
	}

	trimmedDomains := make([]string, 0, len(config.DomainFilter))
	externalDNSDomains := make([]string, 0, len(config.DomainFilter))
	for _, d := range config.DomainFilter {
		if trimmed := strings.TrimSpace(d); trimmed != "" {
			trimmedDomains = append(trimmedDomains, trimmed)
			if strings.HasPrefix(trimmed, "*.") {
				externalDNSDomains = append(externalDNSDomains, trimmed[1:])
				continue
			}
			externalDNSDomains = append(externalDNSDomains, trimmed)
		}
	}

	p := &AbionProvider{
		Client:       client,
		DryRun:       config.DryRun,
		domainFilter: endpoint.NewDomainFilter(externalDNSDomains),
		zoneFilter:   trimmedDomains,
	}

	return p, nil
}

func (p *AbionProvider) GetDomainFilter() endpoint.DomainFilterInterface {
	return p.domainFilter
}

// Records returns the list of records for zones matching the domain filter.
// If no domain filter is configured, all accessible zones are returned.
func (p *AbionProvider) Records(ctx context.Context) ([]*endpoint.Endpoint, error) {
	var endpoints []*endpoint.Endpoint

	zoneIDs, err := p.getFilteredZoneIDs(ctx)
	if err != nil {
		return nil, err
	}

	for _, zoneID := range zoneIDs {
		zone, err := p.Client.GetZone(ctx, zoneID)
		if err != nil {
			return nil, err
		}

		for dnsName, record := range zone.Data.Attributes.Records {
			externalDnsName := p.getExternalDnsDnsName(dnsName, zoneID)
			for recordType, recordDetails := range record {
				values := recordDetails
				// the external-dns TXT registry reads ownership from the first target only, so each ownership value gets its own endpoint
				if recordType == endpoint.RecordTypeTXT {
					values = nil
					for _, recordDetail := range recordDetails {
						if isOwnershipRecord(recordDetail) {
							endpoints = append(endpoints, endpoint.NewEndpointWithTTL(externalDnsName, recordType, recordTTL(recordDetail), recordDetail.Data))
						} else {
							values = append(values, recordDetail)
						}
					}
				}
				if len(values) > 0 {
					endpoints = append(endpoints, newGroupedEndpoint(externalDnsName, recordType, values))
				}
			}
		}
	}

	log.WithFields(log.Fields{
		"endpoints": endpoints,
	}).Debug("Records")

	return endpoints, nil
}

// newGroupedEndpoint returns one endpoint per name and type with all values as targets, as external-dns expects.
// When the values have different TTLs the TTL is reported as not set, so external-dns updates all values to its TTL
// when one is configured.
func newGroupedEndpoint(dnsName string, recordType string, records []abion.Record) *endpoint.Endpoint {
	ttl := recordTTL(records[0])
	targets := make([]string, 0, len(records))
	for _, record := range records {
		targets = append(targets, record.Data)
		if recordTTL(record) != recordTTL(records[0]) {
			ttl = 0
		}
	}
	return endpoint.NewEndpointWithTTL(dnsName, recordType, ttl, targets...)
}

func isOwnershipRecord(record abion.Record) bool {
	_, err := endpoint.NewLabelsFromStringPlain(record.Data)
	return err == nil
}

func recordTTL(record abion.Record) endpoint.TTL {
	if record.TTL == nil {
		return 0
	}
	return endpoint.TTL(*record.TTL)
}

// getFilteredZoneIDs returns zone IDs to process. If a domain filter is configured,
// it returns only those zones directly (skipping the expensive GetZones listing)
// unless the filter contains wildcard patterns, in which case all zones are fetched
// and matched against the patterns. Otherwise, it falls back to listing all zones.
func (p *AbionProvider) getFilteredZoneIDs(ctx context.Context) ([]string, error) {
	if len(p.zoneFilter) > 0 {
		if !p.hasWildcardFilter() {
			log.Debugf("Using domain filter, fetching only zones: %v", p.zoneFilter)
			return p.zoneFilter, nil
		}

		log.Debugf("Wildcard detected in domain filter, fetching all zones and matching against: %v", p.zoneFilter)
		allZones, err := p.fetchAllZoneIDs(ctx)
		if err != nil {
			return nil, err
		}

		var matched []string
		for _, zone := range allZones {
			if p.matchesZoneFilter(zone) {
				matched = append(matched, zone)
			}
		}
		log.Debugf("Wildcard filter matched zones: %v", matched)
		return matched, nil
	}

	return p.fetchAllZoneIDs(ctx)
}

func (p *AbionProvider) fetchAllZoneIDs(ctx context.Context) ([]string, error) {
	var zoneIDs []string
	offset := 0
	for {
		page := &abion.PaginationRequest{
			Offset: offset,
		}

		zonesResponse, err := p.Client.GetZones(ctx, page)
		if err != nil {
			return nil, fmt.Errorf("could not get zones: %w", err)
		}

		for _, zoneData := range zonesResponse.Data {
			zoneIDs = append(zoneIDs, zoneData.ID)
		}

		offset = page.Offset + len(zonesResponse.Data)
		meta := zonesResponse.Meta
		if meta == nil || meta.Pagination == nil {
			log.Warn("Zones response has no pagination, only the zones of the first page are used")
			break
		}
		if len(zonesResponse.Data) == 0 || offset >= meta.Total {
			break
		}
	}

	return zoneIDs, nil
}

// hasWildcardFilter returns true if any entry in the zone filter contains a wildcard.
func (p *AbionProvider) hasWildcardFilter() bool {
	for _, f := range p.zoneFilter {
		if strings.Contains(f, "*") {
			return true
		}
	}
	return false
}

// matchesZoneFilter checks if a zone matches any of the configured filter entries.
// Supports exact matches and wildcard patterns where `*.example.com` matches any
// subdomain of example.com (e.g. sub.example.com, deep.sub.example.com).
func (p *AbionProvider) matchesZoneFilter(zone string) bool {
	for _, filter := range p.zoneFilter {
		if !strings.Contains(filter, "*") {
			if zone == filter {
				return true
			}
			continue
		}

		// *.example.com → match zones ending in .example.com
		if strings.HasPrefix(filter, "*.") {
			suffix := filter[1:] // ".example.com"
			if strings.HasSuffix(zone, suffix) {
				return true
			}
		}
	}
	return false
}

func (p *AbionProvider) endpointsByZone(zoneNameIDMapper provider.ZoneIDName, endpoints []*endpoint.Endpoint) map[string][]*endpoint.Endpoint {
	endpointsByZone := make(map[string][]*endpoint.Endpoint)

	for _, ep := range endpoints {
		zoneID, _ := zoneNameIDMapper.FindZone(ep.DNSName)
		if zoneID == "" {
			log.Debugf("Skipping record %s because no hosted zone matching record DNS Name was detected", ep.DNSName)
			continue
		}
		endpointsByZone[zoneID] = append(endpointsByZone[zoneID], ep)
	}

	return endpointsByZone
}

// ApplyChanges applies a given set of changes for zones
func (p *AbionProvider) ApplyChanges(ctx context.Context, changes *plan.Changes) error {
	zoneNameIDMapper, err := p.populateZoneIdMapper(ctx)
	if err != nil {
		return err
	}

	createsByDomain := p.endpointsByZone(zoneNameIDMapper, changes.Create)
	updatesByDomainNew := p.endpointsByZone(zoneNameIDMapper, changes.UpdateNew)
	updatesByDomainOld := p.endpointsByZone(zoneNameIDMapper, changes.UpdateOld)
	deletesByDomain := p.endpointsByZone(zoneNameIDMapper, changes.Delete)

	if err := p.processCreateActions(ctx, createsByDomain); err != nil {
		return err
	}

	if err := p.processUpdateActions(ctx, updatesByDomainNew, updatesByDomainOld); err != nil {
		return err
	}

	if err := p.processDeleteActions(ctx, deletesByDomain); err != nil {
		return err
	}
	return nil
}

func (p *AbionProvider) populateZoneIdMapper(ctx context.Context) (provider.ZoneIDName, error) {
	zoneIDs, err := p.getFilteredZoneIDs(ctx)
	if err != nil {
		return nil, err
	}

	zoneNameIDMapper := provider.ZoneIDName{}
	for _, zoneId := range zoneIDs {
		zoneNameIDMapper.Add(zoneId, zoneId)
	}
	return zoneNameIDMapper, nil
}

func (p *AbionProvider) processCreateActions(ctx context.Context, createsByDomain map[string][]*endpoint.Endpoint) error {
	for zoneId, createEndpoints := range createsByDomain {

		zone, err := p.Client.GetZone(ctx, zoneId)
		if err != nil {
			return err
		}

		records := make(map[string]map[string][]abion.Record)

		for _, createEndpoint := range createEndpoints {

			dnsName := p.getAbionDnsName(createEndpoint.DNSName, zoneId)

			var data []abion.Record
			for _, target := range createEndpoint.Targets {
				target = p.formatTarget(createEndpoint, target)

				data = append(data, p.createRecord(createEndpoint, target))
			}

			if records[dnsName] == nil {
				records[dnsName] = make(map[string][]abion.Record)
			}

			// add all existing records to make sure to not clear the other zone records on same name level and of same record type
			log.WithFields(
				log.Fields{
					"dnsName": dnsName,
				}).Debug("Checking existing zone records on name level")
			existingRecordsByDNSName, ok := zone.Data.Attributes.Records[dnsName]
			if ok {
				log.WithFields(
					log.Fields{
						"dnsName":    dnsName,
						"recordType": createEndpoint.RecordType,
					}).Debug("Checking existing zone records of same record type on same dns name level")
				existingRecordsOfSameRecordType, ok := existingRecordsByDNSName[createEndpoint.RecordType]
				if ok {
					data = append(data, existingRecordsOfSameRecordType...)
				}
			}

			records[dnsName][createEndpoint.RecordType] = data
		}

		log.WithFields(log.Fields{
			"records": jsonValue{records},
		}).Debug("Create records")

		if p.DryRun {
			continue
		}

		err = p.submitPatchZone(ctx, zoneId, records)
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *AbionProvider) processUpdateActions(ctx context.Context, updatesByDomainNew map[string][]*endpoint.Endpoint, updatesByDomainOld map[string][]*endpoint.Endpoint) error {
	for zoneId, updateEndpointsNew := range updatesByDomainNew {

		currentZone, err := p.Client.GetZone(ctx, zoneId)
		if err != nil {
			log.Warnf("unable to get zone: %s, error: %v", zoneId, err)
			continue
		}

		records := make(map[string]map[string][]abion.Record)

		for _, updateEndpointNew := range updateEndpointsNew {

			dnsName := p.getAbionDnsName(updateEndpointNew.DNSName, zoneId)

			var data []abion.Record
			currentSubDomain, subdomainExist := currentZone.Data.Attributes.Records[dnsName] // subdomain www or @ if root
			if subdomainExist {
				currentRecords, recordsExist := currentSubDomain[updateEndpointNew.RecordType] // current records of type TXT, A, etc., on same dns name/subdomain (@, www, etc)
				if recordsExist {
					for _, target := range updateEndpointNew.Targets {
						// always add the updated (new) changes from external-dns
						target = p.formatTarget(updateEndpointNew, target)
						log.WithFields(
							log.Fields{
								"recordType": updateEndpointNew.RecordType,
								"target":     target,
							}).Debug("Adding updated (new) zone record")
						data = append(data, p.createRecord(updateEndpointNew, target))
					}
					for _, currentRecord := range currentRecords {
						// need to add all the current records which are not included in update (old) changes
						addRecord := true
						for _, updateEndpointsOld := range updatesByDomainOld {
							for _, updateEndpointOld := range updateEndpointsOld {
								if updateEndpointOld.RecordType == updateEndpointNew.RecordType { // make sure compare same record type
									for _, oldTarget := range updateEndpointOld.Targets {
										oldTarget = p.formatTarget(updateEndpointOld, oldTarget)
										if currentRecord.Data == oldTarget { // if any old target matches with current record data, it means it has already been added by the updated (new) changes from external-dns.
											log.WithFields(
												log.Fields{
													"currentRecord": jsonValue{currentRecord},
												}).Debug("Don't add this record as an updated version has already been added by the updated (new) changes from external-dns")
											addRecord = false
										}
									}
								}
							}
						}
						if addRecord {
							log.WithFields(
								log.Fields{
									"currentRecord": jsonValue{currentRecord},
								}).Debug("Adding current zone record")
							data = append(data, currentRecord)
						}
					}
				}
			}

			if records[dnsName] == nil {
				records[dnsName] = make(map[string][]abion.Record)
			}
			records[dnsName][updateEndpointNew.RecordType] = data
		}

		log.WithFields(log.Fields{
			"records": jsonValue{records},
		}).Debug("Update records")

		if p.DryRun {
			continue
		}

		err = p.submitPatchZone(ctx, zoneId, records)
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *AbionProvider) processDeleteActions(ctx context.Context, deletesByDomain map[string][]*endpoint.Endpoint) error {
	for zoneId, deleteEndpoints := range deletesByDomain {

		currentZone, err := p.Client.GetZone(ctx, zoneId)
		if err != nil {
			log.Warnf("unable to get zone: %s, error: %v", zoneId, err)
			continue
		}

		records := make(map[string]map[string][]abion.Record)

		for _, deleteEndpoint := range deleteEndpoints {

			dnsName := p.getAbionDnsName(deleteEndpoint.DNSName, zoneId)

			var data []abion.Record
			currentSubDomain, subDomainExist := currentZone.Data.Attributes.Records[dnsName] // subdomain www or @ if root
			if subDomainExist {
				existingRecordsForRecordType, recordsExist := currentSubDomain[deleteEndpoint.RecordType]
				if recordsExist {
					var targets []string
					for _, target := range deleteEndpoint.Targets {
						target = p.formatTarget(deleteEndpoint, target)
						targets = append(targets, target)
					}

					remainingRecords := slices.DeleteFunc(existingRecordsForRecordType, func(r abion.Record) bool {
						return slices.Contains(targets, r.Data)
					})
					data = remainingRecords
				}
			}

			if records[dnsName] == nil {
				records[dnsName] = make(map[string][]abion.Record)
			}
			records[dnsName][deleteEndpoint.RecordType] = data
		}
		log.WithFields(log.Fields{
			"records": jsonValue{records},
		}).Debug("Delete records")

		if p.DryRun {
			continue
		}

		err = p.submitPatchZone(ctx, zoneId, records)
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *AbionProvider) submitPatchZone(ctx context.Context, zoneId string, records map[string]map[string][]abion.Record) error {
	patchRequest := abion.ZoneRequest{
		Data: abion.Zone{
			Type: "zone",
			ID:   zoneId,
			Attributes: abion.Attributes{
				Records: records,
			},
		},
	}

	_, err := p.Client.PatchZone(ctx, zoneId, patchRequest)
	if err != nil {
		return fmt.Errorf("error updating zone %w", err)
	}

	return nil
}

func (p *AbionProvider) formatTarget(endpoint *endpoint.Endpoint, target string) string {
	if endpoint.RecordType == "CNAME" && !strings.HasSuffix(target, ".") {
		target += "."
	}
	return target
}

func (p *AbionProvider) createRecord(createEndpoint *endpoint.Endpoint, target string) abion.Record {
	record := abion.Record{Data: target}
	if createEndpoint.RecordTTL.IsConfigured() {
		record.TTL = new(int(createEndpoint.RecordTTL))
	}
	return record
}

func (p *AbionProvider) getAbionDnsName(dnsName string, zoneId string) string {
	// adjust name to @ or subDomain, e.g. www
	if zoneId == dnsName {
		return "@"
	} else {
		return strings.TrimSuffix(dnsName, "."+zoneId) // www.abion.com -> www
	}
}

func (p *AbionProvider) getExternalDnsDnsName(dnsName string, zoneId string) string {
	if dnsName == "@" {
		return zoneId
	} else {
		return dnsName + "." + zoneId
	}
}
