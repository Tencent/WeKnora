# Native continuation 21

Frozen source: bb8431d9c906371b325e2e71038877036375663b

1c16db3d26b658f99a533bed97f2a495ce571351 — ALREADY_PRESENT

Complete781-line actual diff read in1..430/431..781, including focus/fullscreen tests. Final DocumentPreview retains scroll-target focus with preventScroll, delayed-render handoff only while focus remains on root, generation of source-specific focus keys, native fullscreen with denial fallback, preserved body overflow, Escape/IME rules, native fullscreenchange synchronization and disposal/late-request cleanup. Toolbar stays visible in errors while fullscreen and reserves normal layout space.

Final source incorporates the later preview toolbar repair: actions may Teleport into host toolbar only outside fullscreen; fullscreen disables teleport and exposes icon buttons with localized title/aria-label, preserving an exit control. Legacy tests were correspondingly updated to assert accessible label/teleport, not removed text captions. HTML is script-enabled only for generated artifacts and remains opaque sandbox allow-scripts without same-origin. KB files/attachments show HTML source. Mermaid viewer waits for fullscreen exit before mounting on body. Parent attachment drawer supplies active=visible; reference source view supplies active and toolbarTarget. Additional PDF source viewer has its own tabbable scroller; this review does not extend legacy automatic focus tests into a full PDF source-locate certification.

No browser, keyboard or rendering test executed in this audit. Fallback fullscreen cannot receive Escape consumed entirely by an iframe, which is why native fullscreen is preferred. PDF source-mode automatic focus is not covered by the legacy iframe tests. This does not replace #530's actual business acceptance or claim file parsing fidelity.
