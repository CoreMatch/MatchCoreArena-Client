import { useEffect, useState } from 'react';
import { Banner, Button, Panel } from '@ha/ui';
import {
  CreateArmorialRWProfile, GetArmorialRWSelection, GetRWLaunchSettings,
  LaunchArmorialRW, LaunchRW, SelectRWGameDirectory,
} from '../../wailsjs/go/main/App';
import { authFetch } from '../session';

type LaunchSettings = {
  supported: boolean;
  enhanced_enabled: boolean;
  armorial_enabled: boolean;
  directory: string;
};

export default function RWLauncher({ signedIn }: { signedIn: boolean }) {
  const [settings, setSettings] = useState<LaunchSettings>();
  const [busy, setBusy] = useState(false);
  const [profiles, setProfiles] = useState<Awaited<ReturnType<typeof GetArmorialRWSelection>>>();
  const [selectedProfile, setSelectedProfile] = useState('');
  const [profileName, setProfileName] = useState('');
  const [notice, setNotice] = useState<{ error: boolean; message: string }>();

  useEffect(() => {
    let live = true;
    GetRWLaunchSettings().then((data) => {
      if (live) setSettings(data as LaunchSettings);
    }).catch(() => {});
    return () => { live = false; };
  }, []);

  useEffect(() => {
    setProfiles(undefined);
    setSelectedProfile('');
    setProfileName('');
  }, [signedIn]);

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

  const loadProfiles = async () => {
    const next = await authFetch(GetArmorialRWSelection);
    setProfiles(next);
    if (!next.profiles.some((profile) => profile.id === selectedProfile)) setSelectedProfile('');
    return next;
  };

  const launchOnline = () => act(async () => {
    const next = await loadProfiles();
    if (!next.profiles.length) return;
    const explicit = next.profiles.some((profile) => profile.id === selectedProfile) ? selectedProfile : '';
    if (selectedProfile && !explicit) throw new Error('The selected RW profile is no longer active.');
    await authFetch(() => LaunchArmorialRW(explicit));
    setNotice({ error: false, message: 'Armorial RW is ready. Open Multiplayer in Rusted Warfare.' });
  });

  const createProfile = () => act(async () => {
    await authFetch(() => CreateArmorialRWProfile(profileName.trim()));
    setProfileName('');
    await loadProfiles();
  });

  return (
    <Panel className="space-y-4 p-6">
      <h2 className="text-2xl font-bold text-ink">Rusted Warfare</h2>
      <p className="break-all text-sm text-ink-muted">{settings.directory || 'Choose your existing Linux game folder.'}</p>
      <div className="flex flex-wrap gap-3">
        <Button variant="outline" disabled={busy} onClick={choose}>Choose game folder</Button>
        <Button variant="outline" disabled={busy || !settings.directory} onClick={() => launch(false)}>Launch Original</Button>
        {signedIn && settings.armorial_enabled && (
          <>
            <Button variant="primary" disabled={busy || !settings.directory} onClick={launchOnline}>Launch Online</Button>
            <Button variant="outline" disabled={busy} onClick={() => act(async () => { await loadProfiles(); })}>Choose RW profile</Button>
          </>
        )}
        {signedIn && settings.enhanced_enabled && (
          <Button variant="primary" disabled={busy || !settings.directory} onClick={() => launch(true)}>Launch Enhanced</Button>
        )}
      </div>
      {signedIn && profiles && (profiles.profiles.length ? (
        <label className="flex flex-wrap items-center gap-3 text-sm">
          RW profile
          <select className="rounded-md border bg-transparent p-2" value={selectedProfile} disabled={busy}
            onChange={(event) => setSelectedProfile(event.target.value)}>
            <option value="">Use {profiles.profiles.find((profile) => profile.id === profiles.selected)?.name || 'default profile'}</option>
            {profiles.profiles.map((profile) => <option key={profile.id} value={profile.id}>{profile.name}</option>)}
          </select>
        </label>
      ) : (
        <form className="flex flex-wrap items-end gap-3" onSubmit={(event) => { event.preventDefault(); void createProfile(); }}>
          <label className="flex flex-col gap-1 text-sm">
            Create your first RW profile
            <input className="rounded-md border bg-transparent p-2" required maxLength={32} value={profileName}
              disabled={busy} onChange={(event) => setProfileName(event.target.value)} />
          </label>
          <Button type="submit" variant="outline" disabled={busy || !profileName.trim()}>Create profile</Button>
        </form>
      ))}
      {notice && <Banner tone={notice.error ? 'danger' : 'ok'}>{notice.message}</Banner>}
    </Panel>
  );
}
