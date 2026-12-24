# AppSync Design System (`DESIGN.md`)

> Guided by [`pbakaus/impeccable`](https://github.com/pbakaus/impeccable) anti-AI-slop principles and Apple Human Interface Guidelines (Clarity · Deference · Depth).

## 1. First-Principles Mental Model
AppSync is **not** a 5-tab enterprise admin panel.  
In the user's mind, it is **two computers sharing a living shelf of software** — with invisible intelligence and effortless safety underneath.

## 2. Anti-AI-Slop Guardrails (Hard Bans)
- **NO** 3-column generic SaaS dashboard skeleton.
- **NO** purple-to-blue neon gradients or glowing cyber backgrounds.
- **NO** raw Unicode emoji icons in chrome/navigation (100% crisp vector SVG icons + real extracted Windows `.exe` icons).
- **NO** status-chip soup (max 1 quiet semantic indicator per row; move secondary metadata into the Quick Look sheet).
- **NO** nested cards inside cards with heavy borders.

## 3. Spatial Architecture (Three Signature Elements)
1. **Top Continuity Bridge Bar**: Centered translucent pill connecting `[ 本机 ] ⇄ [ 目标电脑 ▾ ]`, top-right live AI dot, theme switch, and settings trigger.
2. **Airy Main Stage + Quick Look Popover**:
   - Single unified segmented view (`双机同步` · `我的软件` · `动态记账`);
   - List/Grid toggle for `我的软件` with real `.exe` squircle icons;
   - Clicking any app opens a centered macOS **Quick Look** frosted glass card housing full provenance, cloud share link & extraction code copy, custom-source lock, private vault backup, and Geek deep uninstall.
   - Installing or upgrading morphs the inline button into an Apple-style circular progress ring.
3. **Bottom VisionOS Universal Glass Ornament**:
   - Floating frosted-glass capsule at the bottom center;
   - Unified omnibox: search apps (`Ctrl+K`), paste a pairing code (`8492-jade-fox` / `APPSYNC-LAN:...`) to pair instantly, or drop/pick an `.exe` to enroll — paired with quiet `配对码` and `同步` pills.

## 4. Color Tokens (Dual Theme: Crisp Apple Light Default + Restrained Carbon Dark)
- **Light Mode (Default)**:
  - Canvas: `#F5F5F7`
  - Elevated Surface: `#FFFFFF`
  - Hairline Divider: `rgba(0, 0, 0, 0.06)`
  - Primary Ink: `#1D1D1F` / Secondary Ink: `#6E6E73` / Muted: `#86868B`
  - Primary Action Accent: `#0071E3` (Apple Blue)
  - Semantic Dots Only: Success `#34C759`, Warning/Update `#FF9500`, Destructive `#FF3B30`
- **Dark Mode**:
  - Canvas: `#111113`
  - Elevated Surface: `#1C1C1F`
  - Hairline Divider: `rgba(255, 255, 255, 0.08)`
  - Primary Ink: `#F5F5F7` / Secondary Ink: `#A1A1A6` / Muted: `#6E6E73`
  - Primary Action Accent: `#0A84FF`

## 5. Typography & Rhythm
- UI Font Stack: `-apple-system, BlinkMacSystemFont, "SF Pro Display", "SF Pro Text", "PingFang SC", "Segoe UI Variable", "Microsoft YaHei", sans-serif`
- Version / Code / Pairing Code: `ui-monospace, "SF Mono", "Cascadia Mono", Consolas, monospace`
- Generous negative space, subtle `150–220ms` cubic-bezier transitions, tactile `active:scale-[0.98]` press feedback.

## 6. Window Chrome, Brand Icon & Extracted App Icon Normalization
- **Frameless Rounded Outer Window (Windows 10 & 11)**: Uses Wails v3 DirectComposition per-pixel transparent frameless window (`Frameless: true`, `BackgroundTypeTransparent`, `DisableFramelessWindowDecorations: true`) with an anti-aliased `16px` outer border radius (`rounded-none` when maximized), seamless drag header (`--wails-draggable: drag`), double-click maximize/restore, and unified minimalist window controls.
- **Bespoke Brand Icon**: Custom obsidian superellipse squircle (`#2C303A -> #10131B`) housing a 2×2 app grid where two opposing app tiles remain crisp alabaster white (`#F5F6FA`) and the diagonal pair seamlessly fuses via a luminous lime-cyan-sapphire fluid sync bridge (`#E0FF3F -> #22EFB9 -> #249CFF`, vector source `src/build/appicon.svg`, master `src/build/appicon.png`), embedded into `appsync.exe` via multi-size `.ico` & `.syso`, system tray (`trayicon.png`), top-left header, and welcome guide.
- **High-Res Extracted App Icons**: Extracts 128px/64px `.exe` icons via Win32 `PrivateExtractIconsW`, trims baked-in transparent margins in Go, renders full-bleed square tiles (e.g., Adobe `Ps`/`LrC`, CAD) 100% edge-to-edge inside zero-padding squircles, and optically centers irregular floating logos at 82% span.
