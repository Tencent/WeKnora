import json, subprocess, hashlib
from pathlib import Path
OUT=Path(__file__).resolve().parent
PIN='60bbce22544c4e8568d725c63f6fe5d9ea38696d'
FINAL='71c32af9273482e0dad013d0e3bea2f4d719516c'
def read(name): return json.loads((OUT/name).read_text(encoding='utf-8'))
def write(name,obj): (OUT/name).write_text(json.dumps(obj,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
def git(*args): return subprocess.check_output(['git',*args])
def tree(ref):
    result={}
    for entry in git('ls-tree','-r','-z',ref).split(b'\0'):
        if entry:
            meta,path=entry.decode().split('\t',1); result[path]=meta.split()[2]
    return result
def append(sha,note):
    fragment=read('semantic-review-fragment.json')
    assignment=json.loads(Path('E:/AIData/Codex/knowhub-closeout-final/batch-3/unfinished-commits.json').read_text(encoding='utf-8-sig'))
    paths=next(x['paths'] for x in assignment if x['commit']==sha)
    patch=OUT.parent/'closeout-batch-3/patches'/(sha+'.patch')
    raw=patch.read_bytes()
    assert raw.replace(b'\r\n',b'\n')==git('show','--binary','--format=fuller','--find-renames',sha).replace(b'\r\n',b'\n')
    local,upstream=tree(PIN),tree(FINAL)
    record=dict(decision=note['decision'],module=note['module'],semantic_review='REVIEWED',reviewed_local_sha=PIN,upstream_final_sha=FINAL,difference=note['local'],dependency_review=note['dependencies'],risk=note['risk'],validation='SOURCE_ONLY;TESTS_NOT_RUN;RUNTIME_NOT_RUN;PRODUCTION_NOT_RUN',local_blobs={p:local.get(p) for p in paths+note['anchors']},upstream_final_blobs={p:upstream.get(p) for p in paths},source_references=note['anchors'],canonical_original_patch_sha256=hashlib.sha256(raw).hexdigest(),evidence_document='closeout-batch-3-resumed/README.md',validation_evidence=['closeout-batch-3-resumed/completed-commits.json'],review_provenance='Original complete changed-path diff read in bounded sections; final active consumers and authorization read against fixed 60bbce',coverage_relation={'initial_commit':sha,'final_chain':note.get('chain',[sha]),'scope':'All original changed paths; final consumers and differences described explicitly'})
    record['source_evidence']=[dict(path=p,covered_changed_paths=[p],functions=[],non_function_evidence=note['path_evidence'].get(p,note['behavior']),upstream_final_behavior=note['behavior'],local_behavior=note['local'],original_patch=str(patch)) for p in paths]
    fragment['commits'][sha]=record
    write('semantic-review-fragment.json',fragment)
    write('completed-commits.json',list(fragment['commits']))
    pending=[x for x in assignment if x['commit'] not in fragment['commits']]
    write('unfinished-commits.json',pending)
    assert len(fragment['commits'])+len(pending)==26
    assert set(fragment['commits']).isdisjoint(x['commit'] for x in pending)
    doc=OUT/'README.md'
    text=doc.read_text(encoding='utf-8')
    marker='\n## '+sha
    if marker not in text:
        text+=marker+' — '+note['decision']+'\n\n'+note['behavior']+'\n\n'+note['local']+'\n\n'+note['dependencies']+'\n\nLimits: '+note['risk']+'\n'
    import re
    text=re.sub(r'Additional completed: \*\*\d+/26\*\*\. Pending: \*\*\d+/26\*\*\.',f'Additional completed: **{len(fragment["commits"])}/26**. Pending: **{len(pending)}/26**.',text)
    text=text.replace('bfa7f0ed and eec236b were opened but output truncated; neither is counted reviewed.','bfa7f0ed remains incomplete; eec236b was subsequently completed in bounded reads below.')
    doc.write_text(text,encoding='utf-8')
    print(f'Validated {len(fragment["commits"])}/26 complete; {len(pending)} pending')

if __name__=='__main__':
    append('eec236b27f9613d264be3a52b74c8f0322aca20c',dict(
        decision='ALREADY_PRESENT',module='resource-list-toolbar-tags-layout',
        behavior='Read the entire original 16-path diff in bounded sections, including five locale additions, search and picker tests, removed styles and old markup. It replaces list sidebars with a shared toolbar: all/favorites/recents/workspace or created/joined scopes, nonempty organization options, and search. Search lowercases visible name/description and requires every whitespace-delimited term while preserving object identity/order. It filters already-loaded all/mine/shared lists, resets collapsed sections when query changes, distinguishes search-empty from collection-empty, adds keyboard card navigation and pressed/expanded labels, makes menus click-operated buttons, consolidates responsive card styles and reduced-motion behavior, shows one document tag plus overflow at the footer, groups selected/unselected picker rows, and reuses the org role matrix in a compact creation dialog. Group counts in the picker refer to the loaded/search-filtered tags, not the global selected count.',
        local='Fixed local source retains the search predicate, toolbar events/scopes, per-scope post-filtering, collapsed-section reset, click menus and guarded tag footer. It additionally supports toolbar hideSearch/slot composition, KB discovery filters and sorting within semantic groups. Selected-tag grouping remains in orderedTags. Local picker adds loadFailed/retry, create-forbidden feedback, selectCreateOnly/allowCreate, duplicate-name 409 lookup, and active/KB identity checks on create responses; these improve failure and stale response handling beyond the original UI change. Final upstream also retains the original search and grouping while polishing toolbar compact styling, icons and list sorting. This conclusion covers the original behavior and does not certify every subsequent KB discovery/sort change.',
        dependencies='Read active ResourceListToolbar, matchesResourceQuery and its tests, AgentList/KnowledgeBaseList/OrganizationList filter/menu consumers, DocumentCardView tag footer, KnowledgeTagPicker load/create/rename/delete consumers, organization creation handleSave and orgStore create/error flow. useListUrlState persists KB/agent scope and q via router.replace and restores external route changes; organization search is a local ref. Favorites/recents remain user-local pins. Toolbar organization fetch uses the existing versioned store request; UI filters grant no access. Local RegisterKnowledgeTagRoutes requires Viewer plus KBAccessRead for list and OwnedKBOrAdmin plus KBAccessWrite for mutations, rewriting effective tenant context; TagHandler passes that context to tagService. DocumentCardView disables tag mutation for !canEdit. Picker delete calls seq_id without force and refuses used tags. Creation permission table is descriptive: isAdmin requires current tenant admin (or cross-tenant capability) and owner/org admin in edit mode; handleSave sends store API mutation, reports failure and clears submitting in finally. No new DB schema, background process or deployment config is introduced.',
        risk='Source only; tests were read, not run, and keyboard/popup/mobile appearance was not browser-validated. Search is over fetched metadata, not server full-text. Server tag pagination can omit selected tags from the visible selected group. Toolbar onMounted does not locally catch an organization fetch rejection; retained snapshots and loading/error behavior come from the store/coordinator and are not proof of live revocation. Cosmetic parity is not asserted because local and final upstream styles have later differences. No additional commits are counted from these successor observations.',
        anchors=['frontend/src/components/ResourceListToolbar.vue','frontend/src/components/css/resource-card.less','frontend/src/utils/resourceListSearch.ts','frontend/src/views/agent/AgentList.vue','frontend/src/views/knowledge/KnowledgeBaseList.vue','frontend/src/views/organization/OrganizationList.vue','frontend/src/views/organization/OrganizationSettingsModal.vue','frontend/src/views/knowledge/components/DocumentCardView.vue','frontend/src/views/knowledge/components/KnowledgeTagPicker.vue','frontend/src/composables/useListUrlState.ts','frontend/src/stores/organization.ts','internal/router/routes_knowledge.go','internal/handler/tag.go'],
        path_evidence={}
    ))
