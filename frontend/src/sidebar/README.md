# Right sidebar plugins

The right sidebar is a small compile-time plugin host. A panel is a React
component plus one entry in `registry.ts`; `App.tsx` and the host layout do not
need to change.

## Bundled panels

- `terminal`: persistent per-agent CLI terminals (`panels/TerminalSidebarPanel.tsx`).
- `file-diff`: agent workspace file changes and unified diffs
  (`panels/FileDiffSidebarPanel.tsx`). Backed by
  `GET /api/v1/teams/:teamID/agents/:agentID/diff` and
  `GET /api/v1/teams/:teamID/agents/:agentID/diff/file?path=...`.

## Plugin settings

The Settings page lists every registered panel and can enable or disable it.
The selection is stored in this browser under
`arbor.sidebarDisabledPanels`; at least one panel must stay enabled. Feature
entry points such as "Open Terminal" or "Diff" automatically re-enable their
panel if it was previously disabled.

## Panel contract

`src/sidebar/types.ts` defines:

```ts
interface SidebarPanelProps {
  team: Team;
  agents: Agent[];
  params: SidebarPanelParams | null; // plugin-specific data
  onClose: () => void;
}
```

Panels are responsible for their own content and data loading. The host provides
the drawer/tab chrome, responsive behavior, lazy loading, and open/closed state.

## Add a panel

1. Create `src/sidebar/panels/FileDiffSidebarPanel.tsx`:

```tsx
import type { SidebarPanelProps } from '../types';

export default function FileDiffSidebarPanel({ team, params }: SidebarPanelProps) {
  const fileId = typeof params?.fileId === 'string' ? params.fileId : null;
  return <FileDiffView teamId={team.id} fileId={fileId} />;
}
```

2. Add a literal i18n key (for example `sidebarFileDiff`) to both `zh` and `en`
   in `src/i18n/translations.ts`.

3. Register it in `src/sidebar/registry.ts`:

```ts
const FileDiffSidebarPanel = lazy(() => import('./panels/FileDiffSidebarPanel'));

const registeredPanels: SidebarPanelDefinition[] = [
  // ...terminal...
  {
    id: 'file-diff',
    titleKey: 'sidebarFileDiff',
    icon: FileDiff, // any lucide-react icon
    component: FileDiffSidebarPanel,
    order: 20,
    // Tailwind classes must be literal strings so Tailwind sees them.
    widthClass: 'xl:w-[560px] 2xl:w-[680px]',
  },
];
```

4. Open it from anywhere in the app:

```ts
openSidebarPanel('file-diff', { fileId, path });
```

When the user switches tabs, the previous panel unmounts. Panels that need
server-side state to survive should keep that state on the backend (as the
terminal does with its persistent PTY process).
