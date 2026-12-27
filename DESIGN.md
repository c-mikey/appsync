# AppSync Design System (`DESIGN.md`)

> Guided by [`pbakaus/impeccable`](https://github.com/pbakaus/impeccable) anti-AI-slop principles and Apple Human Interface Guidelines (Clarity · Deference · Depth).

## 1. First-Principles Mental Model
Keep two tasks separate. Which shared apps are missing here? What needs attention on this computer? Installed apps stay in the local inventory regardless of version.

## 2. Anti-AI-Slop Guardrails (Hard Bans)
- **NO** 3-column generic SaaS dashboard skeleton.
- **NO** purple-to-blue neon gradients or glowing cyber backgrounds.
- **NO** raw Unicode emoji icons in chrome/navigation (100% crisp vector SVG icons + real extracted Windows `.exe` icons).
- **NO** status-chip soup (max 1 quiet semantic indicator per row; move secondary metadata into the Quick Look sheet).
- **NO** nested cards inside cards with heavy borders.

## 3. Navigation and actions
- **Window header** — AppSync brand and conditional client update button, device selector, help, appearance and settings. Device menus open above the list toolbar. Arrow keys, Home and End move focus. Escape closes the menu and restores focus.
- **Pinned toolbar** — Two views, `差异清单` and `本机软件`, share a search field. Ctrl/Cmd+K focuses search. Pasting a pairing code opens the pairing flow.
- **差异清单** — Show the selected device, snapshot status and missing apps. Keep pairing, refresh and batch installation in the toolbar. Offer a two-device refresh only with a direct route. For snapshots, offer a local rescan and explain how to renew the remote list. Label each row with its available action. Confirm the installation method before starting. Distinguish a manual download from a verified installation.
- **本机软件** — Keep filters, refresh and list/grid controls with the inventory. Put update review next to the installed version. Open details to inspect installation evidence, correct a download source or begin uninstalling. Manual enrollment and history are under 更多.
- **Dialogs** — Use native modal dialogs for confirmation and secondary sheets. Keep confirmation actions visible when the body scrolls. Escape dismisses only the top layer. Restore focus to the trigger when it still exists. Support keyboard focus, reduced motion and the 880 × 600 minimum desktop window.
- **Release imagery** — Use the [captured views](./README_EN.md) from real scans and a loopback exchange. Keep missing icons visible during diagnosis. Never substitute artwork or invented update offers. The HTML mockups in `docs/` are historical explorations. See [capture instructions](./CONTRIBUTING.md).

## 4. Color Tokens (Dual Theme: Crisp Apple Light Default + Restrained Carbon Dark)
- **Light Mode (Default)**:
  - Canvas: `#F5F5F7`
  - Elevated Surface: `#FFFFFF`
  - Hairline Divider: `rgba(0, 0, 0, 0.075)`
  - Primary Ink: `#1D1D1F` / Secondary Ink: `#53535B` / Muted: `#626269`
  - Primary Action Accent: `#005EBD` for text, `#0068D1` for filled controls
  - Semantic colors: Success `#146A32`, Warning/Update `#8D4000`, Destructive `#BD1424`
- **Dark Mode**:
  - Canvas: `#111113`
  - Elevated Surface: `#1C1C1F`
  - Hairline Divider: `rgba(255, 255, 255, 0.085)`
  - Primary Ink: `#F5F5F7` / Secondary Ink: `#C1C1C7` / Muted: `#ACACB3`
  - Primary Action Accent: `#75BDFF` for text, `#0068D1` for filled controls
  - Semantic colors use `#54DB7D` for success, `#FFB74C` for warnings and `#FF8A80` for destructive text.

## 5. Typography & Rhythm
- UI Font Stack: `-apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Segoe UI Variable", "Microsoft YaHei UI", "Microsoft YaHei", sans-serif`
- Version / Code / Pairing Code: `ui-monospace, "SF Mono", "Cascadia Mono", Consolas, monospace`
- Generous negative space, subtle `150–220ms` cubic-bezier transitions, tactile `active:scale-[0.98]` press feedback.

## 6. Window Chrome, Brand Icon & Extracted App Icon Normalization
- **Frameless Rounded Outer Window (Windows 10 & 11)**: Uses Wails v3 DirectComposition per-pixel transparent frameless window (`Frameless: true`, `BackgroundTypeTransparent`, `DisableFramelessWindowDecorations: true`) with an anti-aliased `16px` outer border radius (`rounded-none` when maximized), seamless drag header (`--wails-draggable: drag`), double-click maximize/restore, and unified minimalist window controls.
- **Bespoke Brand Icon**: Custom obsidian superellipse squircle (`#2C303A -> #10131B`) housing a 2×2 app grid where two opposing app tiles remain crisp alabaster white (`#F5F6FA`) and the diagonal pair seamlessly fuses via a luminous lime-cyan-sapphire fluid sync bridge (`#E0FF3F -> #22EFB9 -> #249CFF`, vector source `src/build/appicon.svg`, master `src/build/appicon.png`), embedded into `appsync.exe` via multi-size `.ico` & `.syso`, system tray (`trayicon.png`), top-left header, and welcome guide.
- **High-Res Extracted App Icons**: Extracts 128px/64px `.exe` icons via Win32 `PrivateExtractIconsW`, trims baked-in transparent margins in Go, renders full-bleed square tiles (e.g., Adobe `Ps`/`LrC`, CAD) 100% edge-to-edge inside zero-padding squircles, and optically centers irregular floating logos at 82% span.
