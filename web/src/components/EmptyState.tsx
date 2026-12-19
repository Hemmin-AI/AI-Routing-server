import React from 'react';
import { cn } from '@/lib/utils';

interface EmptyStateProps {
  icon?: React.ReactNode;
  title: string;
  description?: string;
  action?: React.ReactNode;
  hint?: React.ReactNode;
  className?: string;
}

export function EmptyState({ icon, title, description, action, hint, className }: EmptyStateProps) {
  return (
    <div
      className={cn(
        'flex flex-col items-center justify-center text-center gap-2.5 rounded-lg border border-dashed px-4 py-10 bg-muted/20',
        className,
      )}
    >
      {icon && <div className="text-muted-foreground [&_svg]:h-9 [&_svg]:w-9">{icon}</div>}
      <div className="space-y-1 max-w-md">
        <div className="text-sm font-semibold text-foreground">{title}</div>
        {description && <p className="text-xs text-muted-foreground leading-relaxed">{description}</p>}
      </div>
      {action && <div className="pt-1 flex flex-wrap items-center justify-center gap-2">{action}</div>}
      {hint && <div className="text-[11px] text-muted-foreground pt-1">{hint}</div>}
    </div>
  );
}
