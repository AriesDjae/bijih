package report

import (
	"encoding/json"
	"fmt"

	"github.com/AriesDjae/bijih/internal/domain"
)

const (
	sarifSchemaURI = "https://json.schemastore.org/sarif-2.1.0.json"
	sarifVersion   = "2.1.0"
)

type sarifLog struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool       sarifTool      `json:"tool"`
	Results    []sarifResult  `json:"results"`
	Properties map[string]any `json:"properties,omitempty"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name           string                     `json:"name"`
	InformationURI string                     `json:"informationUri,omitempty"`
	Version        string                     `json:"version,omitempty"`
	Rules          []sarifReportingDescriptor `json:"rules"`
}

type sarifReportingDescriptor struct {
	ID                   string                `json:"id"`
	Name                 string                `json:"name,omitempty"`
	ShortDescription     *sarifMessage         `json:"shortDescription,omitempty"`
	FullDescription      *sarifMessage         `json:"fullDescription,omitempty"`
	Help                 *sarifMessage         `json:"help,omitempty"`
	DefaultConfiguration *sarifReportingConfig `json:"defaultConfiguration,omitempty"`
	Properties           map[string]any        `json:"properties,omitempty"`
}

type sarifReportingConfig struct {
	Level string `json:"level"`
}

type sarifResult struct {
	RuleID              string            `json:"ruleId"`
	Level               string            `json:"level"`
	Message             sarifMessage      `json:"message"`
	Locations           []sarifLocation   `json:"locations,omitempty"`
	PartialFingerprints map[string]string `json:"partialFingerprints,omitempty"`
	Properties          map[string]any    `json:"properties,omitempty"`
}

type sarifMessage struct {
	Text string `json:"text"`
}

type sarifLocation struct {
	LogicalLocations []sarifLogicalLocation `json:"logicalLocations,omitempty"`
}

type sarifLogicalLocation struct {
	Name               string `json:"name"`
	FullyQualifiedName string `json:"fullyQualifiedName,omitempty"`
	Kind               string `json:"kind,omitempty"`
}

func mapSeverityToSARIFLevel(sev domain.Severity) string {
	switch sev {
	case domain.SeverityCritical, domain.SeverityHigh:
		return "error"
	case domain.SeverityMedium:
		return "warning"
	default:
		return "note"
	}
}

// FormatSARIF renders a valid SARIF 2.1.0 document for CI/code-scanning ingestion.
func FormatSARIF(run domain.ShiftRun, catalog []domain.RuleMeta) ([]byte, error) {
	rules := make([]sarifReportingDescriptor, 0, len(catalog))
	seenRules := make(map[string]struct{}, len(catalog))

	for _, meta := range catalog {
		if _, dup := seenRules[meta.ID]; dup {
			continue
		}
		seenRules[meta.ID] = struct{}{}
		props := map[string]any{
			"category":             string(meta.Category),
			"severity":             string(meta.Severity),
			"generates_work_order": meta.GeneratesWorkOrder,
		}
		if meta.SAPDamageCode != "" {
			props["sap_damage_code"] = meta.SAPDamageCode
		}
		if meta.SAPNotifType != "" {
			props["sap_notif_type"] = meta.SAPNotifType
		}
		desc := sarifReportingDescriptor{
			ID:               meta.ID,
			Name:             meta.Title,
			ShortDescription: &sarifMessage{Text: meta.Title},
			DefaultConfiguration: &sarifReportingConfig{
				Level: mapSeverityToSARIFLevel(meta.Severity),
			},
			Properties: props,
		}
		if meta.Description != "" {
			desc.FullDescription = &sarifMessage{Text: meta.Description}
		}
		if meta.RecommendedAction != "" {
			desc.Help = &sarifMessage{Text: meta.RecommendedAction}
		}
		rules = append(rules, desc)
	}

	alerts := sortAlertsCopy(run.Alerts)
	results := make([]sarifResult, 0, len(alerts))

	for _, a := range alerts {
		if _, ok := seenRules[a.RuleID]; !ok {
			seenRules[a.RuleID] = struct{}{}
			title := a.RuleTitle
			if title == "" {
				title = a.RuleID
			}
			desc := sarifReportingDescriptor{
				ID:               a.RuleID,
				Name:             title,
				ShortDescription: &sarifMessage{Text: title},
				DefaultConfiguration: &sarifReportingConfig{
					Level: mapSeverityToSARIFLevel(a.Severity),
				},
				Properties: map[string]any{
					"category": string(a.Category),
					"severity": string(a.Severity),
				},
			}
			if a.RecommendedAction != "" {
				desc.Help = &sarifMessage{Text: a.RecommendedAction}
			}
			rules = append(rules, desc)
		}

		logicalLocs := make([]sarifLogicalLocation, 0, 2)
		if a.FunctionalLocation != "" {
			logicalLocs = append(logicalLocs, sarifLogicalLocation{
				Name:               a.FunctionalLocation,
				FullyQualifiedName: a.FunctionalLocation,
				Kind:               "functional_location",
			})
		}
		assetFQN := a.AssetID
		if a.Zone != "" {
			assetFQN = string(a.Zone) + "/" + a.AssetID
		}
		logicalLocs = append(logicalLocs, sarifLogicalLocation{
			Name:               a.AssetID,
			FullyQualifiedName: assetFQN,
			Kind:               "asset",
		})

		props := map[string]any{
			"alert_id":           a.ID,
			"shift_id":           a.ShiftID,
			"zone":               string(a.Zone),
			"severity":           string(a.Severity),
			"category":           string(a.Category),
			"metric_name":        a.MetricName,
			"observed_value":     a.ObservedValue,
			"threshold_value":    a.ThresholdValue,
			"unit":               a.Unit,
			"recommended_action": a.RecommendedAction,
		}
		if len(a.Evidence) > 0 {
			props["evidence"] = a.Evidence
		}

		results = append(results, sarifResult{
			RuleID:  a.RuleID,
			Level:   mapSeverityToSARIFLevel(a.Severity),
			Message: sarifMessage{Text: a.Message},
			Locations: []sarifLocation{
				{LogicalLocations: logicalLocs},
			},
			PartialFingerprints: map[string]string{
				"bijihAlertSignature": alertSignature(a),
				"alertId":             a.ID,
			},
			Properties: props,
		})
	}

	doc := sarifLog{
		Schema:  sarifSchemaURI,
		Version: sarifVersion,
		Runs: []sarifRun{
			{
				Tool: sarifTool{
					Driver: sarifDriver{
						Name:           "Bijih",
						InformationURI: "https://github.com/AriesDjae/bijih",
						Version:        "0.1.0",
						Rules:          rules,
					},
				},
				Results: results,
				Properties: map[string]any{
					"run_id":            run.RunID,
					"shift_id":          run.ShiftID,
					"scenario":          run.Scenario,
					"seed":              run.Seed,
					"health_score":      run.HealthScore,
					"audit_chain_valid": run.AuditChainValid,
				},
			},
		},
	}

	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode sarif json: %w", err)
	}
	data = append(data, '\n')
	return data, nil
}
