package types

import (
	"strings"
	"testing"
)

func TestNormalizeKnowledgeBasePromptInstructionsTrimsSummary(t *testing.T) {
	kb := &KnowledgeBase{
		SummaryConfig: &KnowledgeBaseSummaryConfig{CustomInstructions: "  focus on liabilities  "},
	}
	NormalizeKnowledgeBasePromptInstructions(kb)
	if kb.SummaryConfig.CustomInstructions != "focus on liabilities" {
		t.Fatalf("got %q", kb.SummaryConfig.CustomInstructions)
	}
}

func TestValidateKnowledgeBasePromptInstructionsSummaryBound(t *testing.T) {
	overLimit := &KnowledgeBase{
		SummaryConfig: &KnowledgeBaseSummaryConfig{
			CustomInstructions: strings.Repeat("a", MaxCustomPromptInstructionsLength+1),
		},
	}
	err := ValidateKnowledgeBasePromptInstructions(overLimit)
	if err == nil {
		t.Fatal("expected a length validation error")
	}
	if !strings.Contains(err.Error(), "summary instructions") {
		t.Fatalf("the error must name the field: %v", err)
	}

	atLimit := &KnowledgeBase{
		SummaryConfig: &KnowledgeBaseSummaryConfig{
			CustomInstructions: strings.Repeat("a", MaxCustomPromptInstructionsLength),
		},
	}
	if err := ValidateKnowledgeBasePromptInstructions(atLimit); err != nil {
		t.Fatalf("the limit is inclusive: %v", err)
	}
}

func TestValidateKnowledgeBasePromptInstructionsIgnoresMissingSummary(t *testing.T) {
	if err := ValidateKnowledgeBasePromptInstructions(&KnowledgeBase{}); err != nil {
		t.Fatalf("a knowledge base without summary config must validate: %v", err)
	}
}

func TestEnsureDefaultsClearsSummaryConfigOutsideDocumentType(t *testing.T) {
	faq := &KnowledgeBase{
		Type:          KnowledgeBaseTypeFAQ,
		SummaryConfig: &KnowledgeBaseSummaryConfig{CustomInstructions: "unused"},
	}
	faq.EnsureDefaults()
	if faq.SummaryConfig != nil {
		t.Fatalf("a non-document knowledge base must not keep summary instructions: %+v", faq.SummaryConfig)
	}

	document := &KnowledgeBase{
		Type:          KnowledgeBaseTypeDocument,
		SummaryConfig: &KnowledgeBaseSummaryConfig{CustomInstructions: "keep me"},
	}
	document.EnsureDefaults()
	if document.SummaryConfig == nil || document.SummaryConfig.CustomInstructions != "keep me" {
		t.Fatalf("a document knowledge base must keep its instructions: %+v", document.SummaryConfig)
	}
}
