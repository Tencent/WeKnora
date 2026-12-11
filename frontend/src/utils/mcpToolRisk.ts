import type { MCPTool, MCPToolApprovalRow, MCPToolRisk, MCPToolRiskOverride } from '@/api/mcp-service'

export const MCP_TOOL_RISKS: readonly MCPToolRisk[] = ['read', 'probe', 'write', 'destructive'] as const

const RISK_RANK: Record<MCPToolRisk, number> = {
  read: 1,
  probe: 2,
  write: 3,
  destructive: 4,
}

export function isValidMcpToolRisk(value: unknown): value is MCPToolRisk {
  return value === 'read' || value === 'probe' || value === 'write' || value === 'destructive'
}

export function mcpToolRiskRank(value: unknown): number {
  return isValidMcpToolRisk(value) ? RISK_RANK[value] : 0
}

/**
 * Mirrors backend approval.DeclaredRisk:
 * only readOnlyHint=true lowers a tool's declared risk to read; all other tools
 * (including those with destructiveHint=true or no annotations) default to write.
 */
export function declaredMcpToolRisk(tool?: Pick<MCPTool, 'annotations'> | null): MCPToolRisk {
  return tool?.annotations?.readOnlyHint === true ? 'read' : 'write'
}

export function explicitMcpToolRisk(
  row?: Pick<MCPToolApprovalRow, 'risk'> | null,
): MCPToolRiskOverride {
  return isValidMcpToolRisk(row?.risk) ? row.risk : ''
}

export function observedMcpToolRisk(
  row?: Pick<MCPToolApprovalRow, 'observed_risk'> | null,
): MCPToolRisk | '' {
  return isValidMcpToolRisk(row?.observed_risk) ? row.observed_risk : ''
}

/**
 * Risk that takes effect when no explicit workspace override is configured:
 * max(observed_risk, declared). Mirrors approval.ToolRisk's non-explicit branch.
 */
export function autoMcpToolRisk(
  tool?: Pick<MCPTool, 'annotations'> | null,
  row?: Pick<MCPToolApprovalRow, 'observed_risk'> | null,
): MCPToolRisk {
  const declared = declaredMcpToolRisk(tool)
  const observed = observedMcpToolRisk(row)
  if (observed && mcpToolRiskRank(observed) > mcpToolRiskRank(declared)) {
    return observed
  }
  return declared
}

/**
 * Mirrors backend approval.ToolRisk: explicit workspace override wins;
 * otherwise max(observed_risk, declared).
 */
export function effectiveMcpToolRisk(
  tool?: Pick<MCPTool, 'annotations'> | null,
  row?: Pick<MCPToolApprovalRow, 'risk' | 'observed_risk'> | null,
): MCPToolRisk {
  const explicit = explicitMcpToolRisk(row)
  if (explicit) return explicit
  return autoMcpToolRisk(tool, row)
}

/**
 * Mirrors backend approval.PendingDowngrade:
 * true when no explicit risk is set and the tool was previously observed at a
 * higher risk than what the server currently declares.
 */
export function isPendingMcpRiskDowngrade(
  tool?: Pick<MCPTool, 'annotations'> | null,
  row?: Pick<MCPToolApprovalRow, 'risk' | 'observed_risk'> | null,
): boolean {
  if (explicitMcpToolRisk(row)) return false
  const declared = declaredMcpToolRisk(tool)
  const observed = observedMcpToolRisk(row)
  return !!observed && mcpToolRiskRank(observed) > mcpToolRiskRank(declared)
}
