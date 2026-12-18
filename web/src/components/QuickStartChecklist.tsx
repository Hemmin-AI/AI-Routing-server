import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ArrowRight, CheckCircle2, ChevronDown, ChevronRight, Circle } from 'lucide-react';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';

export interface ChecklistStep {
  id: string;
  title: string;
  desc: string;
  done: boolean;
  to?: string;
  actionLabel?: string;
}

export function QuickStartChecklist({
  title,
  description,
  steps,
  collapsible = false,
  defaultOpen = true,
  hideWhenComplete = false,
}: {
  title: string;
  description: string;
  steps: ChecklistStep[];
  collapsible?: boolean;
  defaultOpen?: boolean;
  hideWhenComplete?: boolean;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(defaultOpen);
  const completedCount = steps.filter((s) => s.done).length;
  const pct = steps.length > 0 ? Math.round((completedCount / steps.length) * 100) : 0;

  if (hideWhenComplete && steps.length > 0 && completedCount === steps.length) {
    return null;
  }

  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-2 w-full">
          <div className="min-w-0">
            <CardTitle className="text-base">{title}</CardTitle>
            <CardDescription>{description}</CardDescription>
          </div>
          <div className="flex items-center gap-2 shrink-0">
            <Badge variant={completedCount === steps.length ? 'success' : 'secondary'}>
              {t('checklist.progress', { done: completedCount, total: steps.length })}
            </Badge>
            {collapsible && (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="h-7 px-2 text-xs"
                aria-expanded={open}
                onClick={() => setOpen((v) => !v)}
              >
                {open ? t('common.close') : t('checklist.expand')}
                {open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
              </Button>
            )}
          </div>
        </div>
        {collapsible && (
          <div className="h-1.5 w-full rounded-full bg-muted overflow-hidden mt-1" aria-hidden="true">
            <div
              className="h-full rounded-full bg-primary transition-all"
              style={{ width: `${pct}%` }}
            />
          </div>
        )}
      </CardHeader>
      {open && (
        <CardContent className="space-y-2.5">
          {steps.map((s, idx) => (
            <div
              key={s.id}
              className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2.5 rounded-md border p-3 bg-muted/20"
            >
              <div className="flex items-start gap-2.5 min-w-0 flex-1">
                {s.done ? (
                  <CheckCircle2 className="h-5 w-5 text-emerald-500 shrink-0 mt-0.5" />
                ) : (
                  <Circle className="h-5 w-5 text-muted-foreground shrink-0 mt-0.5" />
                )}
                <div className="min-w-0 flex-1">
                  <div className="text-sm font-medium">
                    {idx + 1}. {s.title}
                  </div>
                  <div className="text-xs text-muted-foreground mt-0.5 leading-relaxed">{s.desc}</div>
                </div>
              </div>
              {s.to && s.actionLabel && (
                <div className="pl-7 sm:pl-0 shrink-0">
                  <Button asChild size="sm" variant={s.done ? 'outline' : 'default'} className="w-full sm:w-auto">
                    <Link to={s.to}>
                      {s.actionLabel}
                      <ArrowRight className="h-3.5 w-3.5" />
                    </Link>
                  </Button>
                </div>
              )}
            </div>
          ))}
        </CardContent>
      )}
    </Card>
  );
}
