import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ArrowRight, BookOpen, Check, Copy, KeyRound, MessageSquare } from 'lucide-react';
import { api } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';

export function ConnectGuidePage() {
  const { t } = useTranslation();
  const { hasPermission } = useAuth();
  const [models, setModels] = useState<string[]>([]);
  const [modelsLoading, setModelsLoading] = useState(true);
  const [copiedKey, setCopiedKey] = useState('');
  const baseUrl = window.location.origin;
  const canPlayground = hasPermission('self.playground');
  const canViewUsage = hasPermission('self.usage');

  useEffect(() => {
    let active = true;
    const load = async () => {
      setModelsLoading(true);
      try {
        let loaded = false;
        if (canViewUsage) {
          try {
            const res = await api.myUsage();
            if (active) setModels(res.allowed_models || []);
            loaded = true;
          } catch {
            loaded = false;
          }
        }
        if (!loaded && canPlayground) {
          const res = await api.myPlaygroundModels();
          if (active) setModels((res.models || []).map((m) => m.name));
          loaded = true;
        }
        if (!loaded && active) {
          setModels([]);
        }
      } catch {
        if (active) setModels([]);
      } finally {
        if (active) setModelsLoading(false);
      }
    };
    void load();
    return () => {
      active = false;
    };
  }, [canPlayground, canViewUsage]);

  const copyText = async (key: string, value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      setCopiedKey(key);
      window.setTimeout(() => setCopiedKey((prev) => (prev === key ? '' : prev)), 2000);
    } catch {
      // ignore clipboard failures
    }
  };

  const examples = [
    {
      key: 'openai',
      label: t('connect.openaiLabel'),
      base: `OPENAI_BASE_URL=${baseUrl}/v1`,
      keyLine: 'OPENAI_API_KEY=sk-air-...',
    },
    {
      key: 'anthropic',
      label: t('connect.anthropicLabel'),
      base: `ANTHROPIC_BASE_URL=${baseUrl}`,
      keyLine: 'ANTHROPIC_API_KEY=sk-air-...',
    },
    {
      key: 'gemini',
      label: t('connect.geminiLabel'),
      base: `GOOGLE_GEMINI_BASE_URL=${baseUrl}`,
      keyLine: 'GEMINI_API_KEY=sk-air-...',
    },
  ];

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-bold">{t('connect.title')}</h1>
        <p className="text-sm text-muted-foreground mt-1">{t('connect.subtitle')}</p>
      </div>

      <div className="grid gap-4 md:grid-cols-3">
        <Card>
          <CardHeader>
            <CardTitle className="text-base flex items-center gap-2">
              <KeyRound className="h-4 w-4 text-primary" />
              {t('connect.stepKeyTitle')}
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-3 text-xs text-muted-foreground">
            <p>{t('connect.stepKeyDesc')}</p>
            <Button asChild variant="outline" size="sm">
              <Link to="/keys">
                {t('connect.goKeys')}
                <ArrowRight className="h-3.5 w-3.5" />
              </Link>
            </Button>
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle className="text-base flex items-center gap-2">
              <BookOpen className="h-4 w-4 text-primary" />
              {t('connect.stepBaseTitle')}
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-3 text-xs text-muted-foreground">
            <p>{t('connect.stepBaseDesc')}</p>
            <div className="flex items-center gap-2">
              <code className="min-w-0 flex-1 truncate rounded bg-muted px-2 py-1 font-mono text-foreground">
                {baseUrl}
              </code>
              <Button
                type="button"
                variant="outline"
                size="sm"
                aria-label={t('dashboard.copyBaseUrl')}
                onClick={() => copyText('base', baseUrl)}
              >
                {copiedKey === 'base' ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                {copiedKey === 'base' ? t('common.copied') : t('common.copy')}
              </Button>
            </div>
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle className="text-base flex items-center gap-2">
              <MessageSquare className="h-4 w-4 text-primary" />
              {t('connect.stepPlaygroundTitle')}
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-3 text-xs text-muted-foreground">
            <p>{t('connect.stepPlaygroundDesc')}</p>
            {canPlayground && (
              <Button asChild variant="outline" size="sm">
                <Link to="/playground">
                  {t('connect.goPlayground')}
                  <ArrowRight className="h-3.5 w-3.5" />
                </Link>
              </Button>
            )}
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>{t('connect.envTitle')}</CardTitle>
          <CardDescription>{t('connect.envDesc')}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-2.5">
          {examples.map((item) => (
            <div key={item.key} className="rounded-md bg-muted p-3 space-y-1.5 min-w-0">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="text-[11px] text-muted-foreground font-sans">{item.label}</div>
                <div className="flex gap-1.5">
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="h-6 px-2 text-[11px]"
                    onClick={() => copyText(`${item.key}-base`, item.base)}
                  >
                    {copiedKey === `${item.key}-base` ? t('common.copied') : t('connect.copyBase')}
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="h-6 px-2 text-[11px]"
                    onClick={() => copyText(item.key, `${item.base}\n${item.keyLine}`)}
                  >
                    {copiedKey === item.key ? t('common.copied') : t('connect.copyAll')}
                  </Button>
                </div>
              </div>
              <div className="overflow-x-auto text-xs font-mono">
                <div className="whitespace-pre">{item.base}</div>
                <div className="whitespace-pre text-muted-foreground">{item.keyLine}</div>
              </div>
            </div>
          ))}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t('connect.modelsTitle')}</CardTitle>
          <CardDescription>{t('connect.modelsDesc')}</CardDescription>
        </CardHeader>
        <CardContent>
          {modelsLoading ? (
            <div className="text-sm text-muted-foreground">{t('common.loading')}</div>
          ) : models.length === 0 ? (
            <p className="text-sm text-muted-foreground">{t('connect.noModels')}</p>
          ) : (
            <div className="flex flex-wrap gap-2">
              {models.map((m) =>
                canPlayground ? (
                  <Button key={m} asChild variant="outline" size="sm">
                    <Link to={`/playground?model=${encodeURIComponent(m)}`} title={t('playground.openForModel')}>
                      <span className="font-mono">{m}</span>
                      <Badge variant="secondary" className="text-[10px]">
                        {t('connect.testInPlayground')}
                      </Badge>
                    </Link>
                  </Button>
                ) : (
                  <Badge key={m} variant="outline" className="font-mono">
                    {m}
                  </Badge>
                ),
              )}
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
