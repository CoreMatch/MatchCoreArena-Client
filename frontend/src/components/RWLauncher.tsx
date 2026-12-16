import { useEffect, useState } from 'react';
import { Banner, Button, Panel } from '@ha/ui';
import { GetRWLaunchSettings, LaunchRW, SelectRWGameDirectory } from '../../wailsjs/go/main/App';

type LaunchSettings = {
  supported: boolean;
  enhanced_enabled: boolean;
  directory: string;
};

export default function RWLauncher({ signedIn }: { signedIn: boolean }) {
  const [settings, setSettings] = useState<LaunchSettings>();
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<{ error: boolean; message: string }>();

  useEffect(() => {
    let live = true;
    GetRWLaunchSettings().then((data) => {
      if (live) setSettings(data as LaunchSettings);
    }).catch(() => {});
    return () => { live = false; };
  }, []);

  if (!settings?.supported) return null;

  const act = async (action: () => Promise<void>) => {
    setBusy(true);
    setNotice(undefined);
    try {
      await action();
    } catch (error) {
      setNotice({
        error: true,
        message: (error instanceof Error ? error.message : String(error)) || 'Could not start Rusted Warfare.',
      });
    } finally {
      setBusy(false);
    }
  };

  const choose = () => act(async () => {
    const directory = await SelectRWGameDirectory();
    if (directory) setSettings({ ...settings, directory });
  });

  const launch = (enhanced: boolean) => act(async () => {
    await LaunchRW(enhanced);
    setNotice({
      error: false,
      message: enhanced ? 'Arena adapter ready. Open Multiplayer in Rusted Warfare.' : 'Original Rusted Warfare started.',
    });
  });

  return (
    <Panel className="space-y-4 p-6">
      <h2 className="text-2xl font-bold text-ink">Rusted Warfare</h2>
      <p className="break-all text-sm text-ink-muted">{settings.directory || 'Choose your existing Linux game folder.'}</p>
      <div className="flex flex-wrap gap-3">
        <Button variant="outline" disabled={busy} onClick={choose}>Choose game folder</Button>
        <Button variant="outline" disabled={busy || !settings.directory} onClick={() => launch(false)}>Launch Original</Button>
        {signedIn && settings.enhanced_enabled && (
          <Button variant="primary" disabled={busy || !settings.directory} onClick={() => launch(true)}>Launch Enhanced</Button>
        )}
      </div>
      {notice && <Banner tone={notice.error ? 'danger' : 'ok'}>{notice.message}</Banner>}
    </Panel>
  );
}
