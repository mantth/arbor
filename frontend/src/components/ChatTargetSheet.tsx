import { Check, Hash, MessageSquare, Plus, Trash2, Users } from 'lucide-react';
import type { Agent, ChatGroup, DMSession, GroupSession, Project } from '../types';
import { usePreferences } from '../contexts/AppPreferencesContext';
import { EntityAvatar } from './EntityAvatar';
import { MobileSheet } from './MobileSheet';

interface Props {
  open: boolean;
  onClose: () => void;
  project: Project | null;
  groups: ChatGroup[];
  groupSessions: GroupSession[];
  agents: Agent[];
  dmSessions: DMSession[];
  activeGroupId: string | null;
  activeGroupSessionId: string | null;
  dmAgentId: string | null;
  activeDmSessionId: string | null;
  onOpenChatroom: () => void;
  onOpenGroup: (groupId: string, sessionId?: string | null) => void;
  onCreateGroupSession: (groupId: string) => void;
  onDeleteGroupSession: (session: GroupSession, label: string) => void;
  onOpenAgent: (agentId: string, sessionId?: string | null) => void;
  onCreateDmSession: (agentId: string) => void;
  onDeleteDmSession: (session: DMSession, label: string) => void;
}

export function ChatTargetSheet({
  open,
  onClose,
  project,
  groups,
  groupSessions,
  agents,
  dmSessions,
  activeGroupId,
  activeGroupSessionId,
  dmAgentId,
  activeDmSessionId,
  onOpenChatroom,
  onOpenGroup,
  onCreateGroupSession,
  onDeleteGroupSession,
  onOpenAgent,
  onCreateDmSession,
  onDeleteDmSession,
}: Props) {
  const { t } = usePreferences();
  const chatroomActive = !activeGroupId && !dmAgentId;

  const itemClass = (active: boolean) =>
    `flex w-full items-center gap-2.5 rounded-xl px-3 py-2.5 text-left text-sm transition ${
      active
        ? 'bg-indigo-50 font-medium text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300'
        : 'text-slate-700 hover:bg-slate-50 dark:text-slate-200 dark:hover:bg-slate-800'
    }`;

  return (
    <MobileSheet
      open={open}
      onClose={onClose}
      title={t('chatTargetTitle')}
      heightClassName="max-h-[72dvh]"
      bodyClassName="overflow-y-auto px-4 pb-4"
    >
      {project && (
        <div className="px-2 pb-1.5 pt-1 text-[10px] font-semibold uppercase tracking-wider text-slate-400 dark:text-slate-500">
          {project.name}
        </div>
      )}

      <div className="space-y-0.5">
        <button type="button" onClick={onOpenChatroom} className={itemClass(chatroomActive)}>
          <Hash className="h-4 w-4 shrink-0" />
          <span className="min-w-0 flex-1 truncate">{t('navChatroom')}</span>
          {chatroomActive && <Check className="h-3.5 w-3.5 shrink-0" />}
        </button>

        {groups.length > 0 && (
          <>
            <div className="px-2 pb-0.5 pt-2.5 text-[10px] font-semibold uppercase tracking-wider text-slate-400 dark:text-slate-500">
              {t('navGroups')}
            </div>
            {groups.map((group) => {
              const gSessions = groupSessions.filter((s) => s.group_id === group.id);
              const hasMultiple = gSessions.length > 1;
              const active = activeGroupId === group.id;
              return (
                <div key={group.id}>
                  <div className="flex items-center gap-1">
                    <button
                      type="button"
                      onClick={() => onOpenGroup(group.id)}
                      className={itemClass(active && !hasMultiple)}
                    >
                      <Users className="h-4 w-4 shrink-0" />
                      <span className="min-w-0 flex-1 truncate">{group.name}</span>
                      <span className="font-mono text-[10px] opacity-60">
                        {group.member_agent_ids.length}
                      </span>
                      {active && !hasMultiple && <Check className="h-3.5 w-3.5 shrink-0" />}
                    </button>
                    <button
                      type="button"
                      onClick={() => onCreateGroupSession(group.id)}
                      title={t('groupNewSession')}
                      aria-label={t('groupNewSession')}
                      className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-slate-400 transition hover:bg-slate-100 hover:text-indigo-600 dark:hover:bg-slate-800 dark:hover:text-indigo-400"
                    >
                      <Plus className="h-3.5 w-3.5" />
                    </button>
                  </div>
                  {hasMultiple && (
                    <div className="ml-4 mt-0.5 space-y-0.5 border-l border-slate-200 pl-2 dark:border-slate-800">
                      {gSessions.map((sess, idx) => {
                        const label = sess.title.trim() || t('dmSessionDefaultName', { n: idx + 1 });
                        const sessActive = active && activeGroupSessionId === sess.id;
                        return (
                          <div key={sess.id} className="flex items-center gap-1">
                            <button
                              type="button"
                              onClick={() => onOpenGroup(group.id, sess.id)}
                              className={`flex min-w-0 flex-1 items-center gap-2 rounded-lg px-2.5 py-2 text-left text-xs transition ${
                                sessActive
                                  ? 'bg-indigo-50 font-medium text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300'
                                  : 'text-slate-600 hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-slate-800'
                              }`}
                            >
                              <MessageSquare className="h-3.5 w-3.5 shrink-0 opacity-70" />
                              <span className="min-w-0 flex-1 truncate">{label}</span>
                              {sessActive && <Check className="h-3.5 w-3.5 shrink-0" />}
                            </button>
                            <button
                              type="button"
                              onClick={() => onDeleteGroupSession(sess, label)}
                              title={t('dmSessionRemove')}
                              aria-label={t('dmSessionRemove')}
                              className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-lg text-slate-400 transition hover:bg-rose-50 hover:text-rose-600 dark:hover:bg-rose-950/50 dark:hover:text-rose-400"
                            >
                              <Trash2 className="h-3 w-3" />
                            </button>
                          </div>
                        );
                      })}
                    </div>
                  )}
                </div>
              );
            })}
          </>
        )}

        {agents.length > 0 && (
          <>
            <div className="px-2 pb-0.5 pt-2.5 text-[10px] font-semibold uppercase tracking-wider text-slate-400 dark:text-slate-500">
              {t('navDirectMessages')}
            </div>
            {agents.map((agent) => {
              const agentSessions = dmSessions.filter((s) => s.agent_id === agent.id);
              const hasMultiple = agentSessions.length > 1;
              const active = dmAgentId === agent.id;
              return (
                <div key={agent.id}>
                  <div className="flex items-center gap-1">
                    <button
                      type="button"
                      onClick={() => onOpenAgent(agent.id)}
                      className={itemClass(active && !hasMultiple)}
                    >
                      <EntityAvatar
                        id={agent.id}
                        name={agent.name}
                        role={agent.role}
                        online={agent.online}
                        size="xs"
                      />
                      <span className="min-w-0 flex-1 truncate">{agent.name}</span>
                      {active && !hasMultiple && <Check className="h-3.5 w-3.5 shrink-0" />}
                    </button>
                    <button
                      type="button"
                      onClick={() => onCreateDmSession(agent.id)}
                      title={t('dmNewSession')}
                      aria-label={t('dmNewSession')}
                      className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-slate-400 transition hover:bg-slate-100 hover:text-indigo-600 dark:hover:bg-slate-800 dark:hover:text-indigo-400"
                    >
                      <Plus className="h-3.5 w-3.5" />
                    </button>
                  </div>
                  {hasMultiple && (
                    <div className="ml-4 mt-0.5 space-y-0.5 border-l border-slate-200 pl-2 dark:border-slate-800">
                      {agentSessions.map((sess, idx) => {
                        const label = sess.title.trim() || t('dmSessionDefaultName', { n: idx + 1 });
                        const sessActive = active && activeDmSessionId === sess.id;
                        return (
                          <div key={sess.id} className="flex items-center gap-1">
                            <button
                              type="button"
                              onClick={() => onOpenAgent(agent.id, sess.id)}
                              className={`flex min-w-0 flex-1 items-center gap-2 rounded-lg px-2.5 py-2 text-left text-xs transition ${
                                sessActive
                                  ? 'bg-indigo-50 font-medium text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300'
                                  : 'text-slate-600 hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-slate-800'
                              }`}
                            >
                              <MessageSquare className="h-3.5 w-3.5 shrink-0 opacity-70" />
                              <span className="min-w-0 flex-1 truncate">{label}</span>
                              {sessActive && <Check className="h-3 w-3 shrink-0" />}
                            </button>
                            <button
                              type="button"
                              onClick={() => onDeleteDmSession(sess, label)}
                              title={t('dmSessionRemove')}
                              aria-label={t('dmSessionRemove')}
                              className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-lg text-slate-400 transition hover:bg-rose-50 hover:text-rose-600 dark:hover:bg-rose-950/50 dark:hover:text-rose-400"
                            >
                              <Trash2 className="h-3 w-3" />
                            </button>
                          </div>
                        );
                      })}
                    </div>
                  )}
                </div>
              );
            })}
          </>
        )}
      </div>
    </MobileSheet>
  );
}
