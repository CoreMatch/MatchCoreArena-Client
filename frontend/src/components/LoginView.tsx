import { Asset, Button, Panel, Spinner } from '@ha/ui';

export default function LoginView({ busy, error, retry }: {
  busy: boolean;
  error: string;
  retry: () => void;
}) {
  return (
    <div className="flex min-h-[85vh] items-center justify-center">
      <Panel className="w-full max-w-lg p-10 text-center">
        <div className="mb-4 flex justify-center">
          <Asset id="brand-mca" size={64} className="text-accent" />
        </div>
        <h1 className="text-display font-bold tracking-tight text-ink">
          MatchCore<span className="text-accent">Arena</span>
        </h1>
        <p role="status" className="my-6 text-base text-ink-muted">
          {busy ? '正在连接 SamuelClient…' : error || '请打开 SamuelClient 并登录，然后重试。'}
        </p>
        <Button disabled={busy} onClick={retry}>{busy ? <Spinner /> : '重试'}</Button>
      </Panel>
    </div>
  );
}
