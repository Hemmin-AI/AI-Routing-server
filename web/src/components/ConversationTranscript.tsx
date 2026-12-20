import { useTranslation } from 'react-i18next';
import type { ConversationMessage } from '@/lib/api';
import { Badge } from '@/components/ui/badge';

function renderContent(content: unknown): string {
  if (content == null) return '';
  if (typeof content === 'string') return content;
  if (Array.isArray(content)) {
    const parts: string[] = [];
    for (const block of content) {
      if (typeof block === 'string') {
        parts.push(block);
      } else if (block && typeof block === 'object') {
        const b = block as Record<string, unknown>;
        if (typeof b.text === 'string') parts.push(b.text);
        else if (typeof b.content === 'string') parts.push(b.content);
        else parts.push(JSON.stringify(block, null, 2));
      }
    }
    return parts.join('\n');
  }
  try {
    return JSON.stringify(content, null, 2);
  } catch {
    return String(content);
  }
}

function roleTone(role: string): 'secondary' | 'success' | 'outline' | 'warning' {
  switch (role) {
    case 'assistant':
      return 'success';
    case 'system':
      return 'warning';
    case 'tool':
      return 'outline';
    default:
      return 'secondary';
  }
}

export function ConversationTranscript({ messages }: { messages: ConversationMessage[] }) {
  const { t } = useTranslation();
  if (messages.length === 0) {
    return <div className="text-xs text-muted-foreground py-4">{t('logs.transcriptEmpty')}</div>;
  }
  return (
    <div className="space-y-2">
      {messages.map((m, idx) => {
        const text = renderContent(m.content);
        return (
          <div key={idx} className="rounded-md border p-3 text-xs">
            <div className="mb-1.5 flex items-center gap-2">
              <Badge variant={roleTone(m.role)}>{m.role || 'user'}</Badge>
              {m.name && <span className="font-mono text-[11px] text-muted-foreground">{m.name}</span>}
              {m.tool_call_id && (
                <span className="font-mono text-[11px] text-muted-foreground">#{m.tool_call_id}</span>
              )}
            </div>
            {text && <pre className="whitespace-pre-wrap break-words font-sans text-xs">{text}</pre>}
            {m.tool_calls != null && (
              <pre className="mt-1.5 whitespace-pre-wrap break-words rounded bg-muted p-2 font-mono text-[11px]">
                {typeof m.tool_calls === 'string' ? m.tool_calls : JSON.stringify(m.tool_calls, null, 2)}
              </pre>
            )}
          </div>
        );
      })}
    </div>
  );
}
