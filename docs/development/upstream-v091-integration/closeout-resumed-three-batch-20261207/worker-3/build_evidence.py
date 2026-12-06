import json, subprocess, hashlib
from pathlib import Path

OUT = Path(__file__).resolve().parent
PIN = '60bbce22544c4e8568d725c63f6fe5d9ea38696d'
FINAL = '71c32af9273482e0dad013d0e3bea2f4d719516c'
SHA = '7e82ee33dcefc398ca455775700bdf8730054aa5'
assignment = json.loads(Path('E:/AIData/Codex/knowhub-closeout-final/batch-3/unfinished-commits.json').read_text(encoding='utf-8-sig'))
def git(*args):
    return subprocess.check_output(['git', *args])
def blobs(ref, paths):
    return {p: git('rev-parse', ref+':'+p).decode().strip() for p in paths}
def write(name, obj):
    (OUT/name).write_text(json.dumps(obj, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')
paths = next(x['paths'] for x in assignment if x['commit']==SHA)
patch = Path('E:/AIData/Codex/knowhub-closeout-final/batch-3/diffs')/(SHA+'.patch')
if not patch.exists():
    patch = OUT.parent/'closeout-batch-3/patches'/(SHA+'.patch')
assert patch.exists()
raw = patch.read_bytes()
assert raw.replace(b'\r\n',b'\n') == git('show','--binary','--format=fuller','--find-renames',SHA).replace(b'\r\n',b'\n')
assert len(assignment)==26
behavior = 'The original eight-path addition is an offline promotional animation, not a frontend application feature. index.html defines ten overlapping scenes over 112 seconds, constructs simulated RAG/MCP/skills/browser/wiki output from constants, exposes window.render(t)/DUR, and draws a seeded graph. The browser scene changes text in span elements and never submits a real order. Query t selects a frame and play schedules requestAnimationFrame. render.mjs opens the file URL in Chromium, waits for fonts, takes stills or 30 FPS PNG frames, respects ffmpeg pipe backpressure and propagates a nonzero ffmpeg close code. make-logos.py crops the repository logo, reconstructs alpha against white and recolors navy lettering for dark backgrounds. package.json pins playwright-core 1.49.1; generated stills, node_modules, lockfile and MP4 files are ignored.'
local = 'Fixed local source retains all eight files and the same independently read behavior as final upstream. The page loads repository-relative brand icons and Feishu glyph; it makes no fetch/API/auth requests, does not consume actual conversations, and does not execute the displayed terminal commands or MCP calls. Its only entry points are direct HTML viewing and package-local render/stills scripts. No product authorization or database migration is introduced. Marketing statements, 27-provider count, v0.8.2 example and Tencent branding remain sample promotional content, not evidence for enterprise runtime capability or current release identity.'
dependency = 'Read README, package scripts, full HTML/CSS/JS timeline and scene construction, renderer and logo generator. Verified fixed local docs/images/logo.png and frontend Feishu glyph plus shared homepage brands tree. Searched fixed frontend/package.json, Vite config, Dockerfile, docker-compose.yml and .github for intro-video integration: none found. Persistence is limited to local stills/MP4 and generated PNG logos; ffmpeg receives -y and can overwrite the operator-selected output. CHROME_PATH chooses an executable. Browser launch, page navigation, screenshot and missing ffmpeg errors have no enclosing finally; errors can leave Chromium running. No tenant, user, permission, session or datastore call exists in this tooling, so server authorization is not applicable to this commit.'
risk = 'SOURCE_ONLY. No browser, renderer, Pillow conversion, ffmpeg, npm installation, server, model, build or deployment was run. PNG additions are retained opaque assets whose git blobs and generator were checked; visual appearance was not assessed. The claimed deterministic frame rendering has limits: stream caches by text length and character count, query numbers are unvalidated, and some scene state relies on previously applied DOM changes. This is acceptable as retained optional source, not a validated movie or a production capability. No semantic completion is inferred for any other assigned commit.'
anchors = ['misc/intro-video/index.html:render', 'misc/intro-video/index.html:BR_STEPS', 'misc/intro-video/index.html:stream', 'misc/intro-video/render.mjs', 'misc/intro-video/make-logos.py', 'misc/intro-video/package.json', 'misc/intro-video/README.md']
review = dict(decision='ALREADY_PRESENT', module='optional-intro-video-source', semantic_review='REVIEWED', reviewed_local_sha=PIN, upstream_final_sha=FINAL, difference=local, dependency_review=dependency, risk=risk, validation='SOURCE_ONLY;TESTS_NOT_RUN;RUNTIME_NOT_RUN;PRODUCTION_NOT_RUN', local_blobs=blobs(PIN,paths), upstream_final_blobs=blobs(FINAL,paths), source_references=anchors, canonical_original_patch_sha256=hashlib.sha256(raw).hexdigest(), evidence_document='closeout-batch-3-resumed/README.md', validation_evidence=['closeout-batch-3-resumed/completed-commits.json'], review_provenance='Fresh original-diff and final-source review; fixed local source 60bbce; no inherited unfinished note counted', coverage_relation={'initial_commit':SHA,'final_chain':[SHA],'scope':'All eight original changed paths; no successor behavior changes in final upstream or fixed local tree'})
review['source_evidence'] = [dict(path=p,covered_changed_paths=[p],functions=[],non_function_evidence='Original addition and final retained file read; binary PNG visual inspection excluded explicitly.',upstream_final_behavior=behavior,local_behavior=local,original_patch=str(patch)) for p in paths]
write('semantic-review-fragment.json',dict(schema_version=1,source_sha=PIN,commits={SHA:review}))
write('completed-commits.json',[SHA])
write('unfinished-commits.json',[x for x in assignment if x['commit']!=SHA])
write('development-queue.json',dict(scope='Reviewed commits only; no implementation need found for optional video source',items=[]))
(OUT/'README.md').write_text('# Batch 3 resumed source review checkpoint\n\nFixed local source `'+PIN+'`; final upstream `'+FINAL+'`. Production candidate fefa6157 is independent.\n\nAdditional completed: **1/26**. Pending: **25/26**. This checkpoint is incomplete and must not be merged as completion of the full assigned batch. Previously accepted PR535/536 reviews are not recounted.\n\n## '+SHA+' — ALREADY_PRESENT\n\n'+behavior+'\n\n'+local+'\n\n'+dependency+'\n\nLimits: '+risk+'\n\nAll eight paths have exact verifiable local and upstream blob references in semantic-review-fragment.json. The original patch is reused from the existing isolated workspace cache because the dispatch-named batch-3/diffs directory does not exist. bfa7f0ed and eec236b were opened but output truncated; neither is counted reviewed. All other assigned items still require complete semantic review.\n\nDeliverables: semantic-review-fragment.json, completed-commits.json, unfinished-commits.json, development-queue.json, README.md. build_evidence.py reproducibly writes this checkpoint and verifies the reused original patch and exact assignment partition. No production source or formal matrix/inventory/review files changed.\n',encoding='utf-8')
assert set([SHA]).isdisjoint(x['commit'] for x in assignment if x['commit']!=SHA)
assert len(assignment)-1==25
print('Validated checkpoint: 1 additional completed; 25 pending; fixed source '+PIN)
