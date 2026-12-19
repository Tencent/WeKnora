import assert from 'node:assert/strict'
import test from 'node:test'
import {
  MCP_TOOL_RISKS,
  autoMcpToolRisk,
  declaredMcpToolRisk,
  effectiveMcpToolRisk,
  explicitMcpToolRisk,
  isPendingMcpRiskDowngrade,
  isValidMcpToolRisk,
  mcpToolRiskRank,
  observedMcpToolRisk,
} from './mcpToolRisk'

test('declaredMcpToolRisk only lowers to read when readOnlyHint is strictly true', () => {
  assert.equal(declaredMcpToolRisk(undefined), 'write')
  assert.equal(declaredMcpToolRisk(null), 'write')
  assert.equal(declaredMcpToolRisk({}), 'write')
  assert.equal(declaredMcpToolRisk({ annotations: {} }), 'write')
  assert.equal(declaredMcpToolRisk({ annotations: { readOnlyHint: false } }), 'write')
  assert.equal(declaredMcpToolRisk({ annotations: { readOnlyHint: 'true' as unknown as boolean } }), 'write')
  assert.equal(declaredMcpToolRisk({ annotations: { readOnlyHint: 1 as unknown as boolean } }), 'write')
  assert.equal(declaredMcpToolRisk({ annotations: { destructiveHint: true } }), 'write')
  assert.equal(declaredMcpToolRisk({ annotations: { readOnlyHint: false, destructiveHint: true } }), 'write')
  assert.equal(declaredMcpToolRisk({ annotations: { readOnlyHint: true } }), 'read')
})

test('mcpToolRiskRank preserves strict ordering read < probe < write < destructive', () => {
  assert.deepEqual(MCP_TOOL_RISKS, ['read', 'probe', 'write', 'destructive'])
  assert.ok(mcpToolRiskRank('') === 0)
  assert.ok(mcpToolRiskRank('unknown') === 0)
  assert.ok(mcpToolRiskRank('read') < mcpToolRiskRank('probe'))
  assert.ok(mcpToolRiskRank('probe') < mcpToolRiskRank('write'))
  assert.ok(mcpToolRiskRank('write') < mcpToolRiskRank('destructive'))
})

test('effectiveMcpToolRisk handles missing row and prioritizes explicit risk over observed and declared risk', () => {
  const readOnlyTool = { annotations: { readOnlyHint: true } }
  const writeTool = { annotations: { readOnlyHint: false } }

  assert.equal(effectiveMcpToolRisk(readOnlyTool, undefined), 'read')
  assert.equal(effectiveMcpToolRisk(writeTool, null), 'write')
  assert.equal(effectiveMcpToolRisk(readOnlyTool, { risk: 'destructive', observed_risk: 'read' }), 'destructive')
  assert.equal(effectiveMcpToolRisk(writeTool, { risk: 'read', observed_risk: 'write' }), 'read')
  assert.equal(effectiveMcpToolRisk(writeTool, { risk: 'probe', observed_risk: 'write' }), 'probe')
  // Invalid explicit value falls back to auto resolution.
  assert.equal(effectiveMcpToolRisk(readOnlyTool, { risk: 'unknown', observed_risk: '' }), 'read')
})

test('observed_risk only raises automatic risk and flags pending downgrade until explicitly overridden', () => {
  const readOnlyTool = { annotations: { readOnlyHint: true } }
  const writeTool = {}

  // Service previously declared write, now declares readOnlyHint=true: stays write + flagged.
  assert.equal(autoMcpToolRisk(readOnlyTool, { observed_risk: 'write' }), 'write')
  assert.equal(effectiveMcpToolRisk(readOnlyTool, { risk: '', observed_risk: 'write' }), 'write')
  assert.equal(isPendingMcpRiskDowngrade(readOnlyTool, { risk: '', observed_risk: 'write' }), true)

  // Probe observed on a readOnly tool also triggers downgrade protection.
  assert.equal(autoMcpToolRisk(readOnlyTool, { observed_risk: 'probe' }), 'probe')
  assert.equal(isPendingMcpRiskDowngrade(readOnlyTool, { risk: '', observed_risk: 'probe' }), true)

  // Destructive observed on a write tool also triggers downgrade protection.
  assert.equal(autoMcpToolRisk(writeTool, { observed_risk: 'destructive' }), 'destructive')
  assert.equal(isPendingMcpRiskDowngrade(writeTool, { risk: '', observed_risk: 'destructive' }), true)

  // Equal observed and declared risk is NOT a pending downgrade.
  assert.equal(isPendingMcpRiskDowngrade(readOnlyTool, { risk: '', observed_risk: 'read' }), false)
  assert.equal(isPendingMcpRiskDowngrade(writeTool, { risk: '', observed_risk: 'write' }), false)

  // Once workspace explicitly sets risk=read, downgrade is accepted and no longer pending.
  assert.equal(effectiveMcpToolRisk(readOnlyTool, { risk: 'read', observed_risk: 'write' }), 'read')
  assert.equal(isPendingMcpRiskDowngrade(readOnlyTool, { risk: 'read', observed_risk: 'write' }), false)
  // Auto preview still tells the admin what clearing back to auto would resolve to.
  assert.equal(autoMcpToolRisk(readOnlyTool, { observed_risk: 'write' }), 'write')

  // Service escalated from read to write: immediate write, not a pending downgrade.
  assert.equal(effectiveMcpToolRisk(writeTool, { risk: '', observed_risk: 'read' }), 'write')
  assert.equal(isPendingMcpRiskDowngrade(writeTool, { risk: '', observed_risk: 'read' }), false)
})

test('risk helpers reject empty or unknown strings cleanly', () => {
  assert.equal(isValidMcpToolRisk('read'), true)
  assert.equal(isValidMcpToolRisk('probe'), true)
  assert.equal(isValidMcpToolRisk('write'), true)
  assert.equal(isValidMcpToolRisk('destructive'), true)
  assert.equal(isValidMcpToolRisk(''), false)
  assert.equal(isValidMcpToolRisk('admin'), false)
  assert.equal(isValidMcpToolRisk(null), false)
  assert.equal(explicitMcpToolRisk(undefined), '')
  assert.equal(explicitMcpToolRisk({ risk: '' }), '')
  assert.equal(explicitMcpToolRisk({ risk: 'bad' }), '')
  assert.equal(observedMcpToolRisk(null), '')
  assert.equal(observedMcpToolRisk({ observed_risk: 'bad' }), '')
})
