import { useEffect } from 'react';
import { useBlocker } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { useAuth } from '@/context/AuthContext';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';

interface UnsavedChangesDialogProps {
  when: boolean;
  title?: string;
  description?: string;
}

export function UnsavedChangesDialog({ when, title, description }: UnsavedChangesDialogProps) {
  const { t } = useTranslation();
  const { user } = useAuth();
  const shouldBlock = when && Boolean(user);

  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) =>
      shouldBlock && currentLocation.pathname !== nextLocation.pathname,
  );

  useEffect(() => {
    if (!shouldBlock && blocker.state === 'blocked') {
      blocker.reset?.();
    }
  }, [shouldBlock, blocker]);

  useEffect(() => {
    if (!shouldBlock) return;
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [shouldBlock]);

  return (
    <Dialog
      open={blocker.state === 'blocked'}
      onOpenChange={(open) => {
        if (!open && blocker.state === 'blocked') {
          blocker.reset?.();
        }
      }}
    >
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{title || t('common.unsavedDialogTitle')}</DialogTitle>
          <DialogDescription>{description || t('common.unsavedDialogDesc')}</DialogDescription>
        </DialogHeader>
        <div className="flex justify-end gap-2 pt-2">
          <Button
            type="button"
            variant="outline"
            onClick={() => {
              if (blocker.state === 'blocked') blocker.reset?.();
            }}
          >
            {t('common.stayAndEdit')}
          </Button>
          <Button
            type="button"
            variant="destructive"
            onClick={() => {
              if (blocker.state === 'blocked') blocker.proceed?.();
            }}
          >
            {t('common.discardAndLeave')}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
