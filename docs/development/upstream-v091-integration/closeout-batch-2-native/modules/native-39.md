# Native continuation 39

Frozen source: bb8431d9c906371b325e2e71038877036375663b

8b1a64004d4a19fa288c60453ce40839905e0f10 — ALREADY_PRESENT

Complete659-line actual diff read in1..350/351..659, including all five locale bundles. Final MCP endpoint settings uses Configure/Connect steps in one SettingDrawer. Successful create/rotate opens step2 with one-time plaintext token, existing Connection info opens same step with placeholder, three client snippets appear as tabs, Finish closes, overlay close is disabled while fresh token exists. Separate token modal is removed.

Final create/rotate API response token feeds freshToken, new/existing open operations reset wizard/tab state, closeDrawer clears displayed token. saveForm builds explicit endpoint scope/tools/default-agent/rate payload and does not put plaintext token in update payload. Snippets use current endpoint URL and token-or-placeholder, JSON builders serialize data; clipboard helper only copies and reports status. View permission is admin computed locally, while actual backend authentication and endpoint execution belong to separate large #3371 review. SettingDrawer persists only resize preference under its storage-key; this component does not persist token in browser storage.

No actual token issuance, rotation, clipboard, browser or client command run. Shown-once is UI behavior, not secure memory zeroization: editing holds create/rotate response until replaced. Claude shell example does not add shell quoting for arbitrary URL; snippet correctness/security is not newly certified here. Built-in MCP feature's large implementation commit remains unreviewed.
