package evumarketing

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
)

const PlatformGoogle = "google"

// Agent is the Google platform tool set for the evumarketing agent. It is
// intentionally separate from the image agent and evuads asset-rendering CLI.
type Agent struct {
	client  *Client
	mu      sync.Mutex
	pending map[string]AssetMutationPlan
}

func (a *Agent) Name() string     { return "evumarketing" }
func (a *Agent) Platform() string { return PlatformGoogle }

func NewAgent(client *Client) *Agent {
	return &Agent{client: client, pending: make(map[string]AssetMutationPlan)}
}

type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ToolDefinitions returns the small API tool registry exposed to an LLM loop.
func (a *Agent) ToolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{Name: "list_accessible_customers", Description: "List Google Ads customer accounts directly accessible to the authenticated user.", Parameters: json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`)},
		{Name: "query_ads_metrics", Description: "Run a read-only Google Ads Query Language query for campaigns, ad groups, keywords, search terms, or metrics.", Parameters: json.RawMessage(`{"type":"object","properties":{"customerId":{"type":"string","description":"Ten digit customer ID, hyphens optional"},"gaql":{"type":"string","description":"Read-only GAQL SELECT query"}},"required":["customerId","gaql"],"additionalProperties":false}`)},
		{Name: "create_asset_or_mutate", Description: "Validate an asset mutation and return its preview. The application must obtain explicit user approval before applying the returned proposal.", Parameters: json.RawMessage(`{"type":"object","properties":{"customerId":{"type":"string"},"operations":{"type":"array","items":{"type":"object"}}},"required":["customerId","operations"],"additionalProperties":false}`)},
	}
}

// Call dispatches one tool call. Asset calls without a proposal ID always run
// validateOnly=true and return a proposal ID. Applying is deliberately
// separate from LLM dispatch and must be invoked by an application approval gate.
func (a *Agent) Call(ctx context.Context, name string, arguments json.RawMessage) (json.RawMessage, error) {
	switch name {
	case "list_accessible_customers":
		if !validObjectArgs(arguments) {
			return nil, fmt.Errorf("arguments must be an empty JSON object")
		}
		result, err := a.client.ListAccessibleCustomers(ctx)
		return marshalToolResult(result, err)
	case "query_ads_metrics":
		var args struct {
			CustomerID string `json:"customerId"`
			GAQL       string `json:"gaql"`
		}
		if err := json.Unmarshal(arguments, &args); err != nil {
			return nil, err
		}
		result, err := a.client.RunGAQL(ctx, args.CustomerID, args.GAQL)
		return marshalToolResult(result, err)
	case "create_asset_or_mutate":
		var args struct {
			CustomerID string `json:"customerId"`
			Operations []any  `json:"operations"`
		}
		if err := json.Unmarshal(arguments, &args); err != nil {
			return nil, err
		}
		plan, err := a.client.ValidateAssets(ctx, args.CustomerID, args.Operations)
		if err != nil {
			return nil, err
		}
		id, err := newProposalID()
		if err != nil {
			return nil, err
		}
		a.mu.Lock()
		a.pending[id] = plan
		a.mu.Unlock()
		return json.Marshal(map[string]any{"proposalId": id, "validation": plan.Validation(), "requiresUserApproval": true})
	default:
		return nil, fmt.Errorf("unknown Google Ads tool %q", name)
	}
}

// ApproveProposal applies a validated proposal after the host application has
// collected explicit user approval. The LLM tool dispatcher cannot invoke this.
func (a *Agent) ApproveProposal(ctx context.Context, proposalID string) (json.RawMessage, error) {
	a.mu.Lock()
	plan, ok := a.pending[proposalID]
	if ok {
		delete(a.pending, proposalID)
	}
	a.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("unknown or already used proposal ID")
	}
	result, err := a.client.ApplyValidatedAssets(ctx, plan, true)
	return marshalToolResult(result, err)
}

func validObjectArgs(raw json.RawMessage) bool {
	var values map[string]json.RawMessage
	return json.Unmarshal(raw, &values) == nil && values != nil && len(values) == 0
}

func marshalToolResult(value any, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func newProposalID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}
