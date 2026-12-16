import { useEffect, useRef, useState } from 'react';
import { Banner, Button } from '@ha/ui';
import { AnswerRWBindingPrompt, GetRWBindingPrompt } from '../../wailsjs/go/main/App';
import { EventsOn } from '../../wailsjs/runtime/runtime';

type Prompt = { id: string; account_uid: string; lobby: string; game_name: string; identity_ref: string };
const results: Record<string, string> = {
  confirmed: 'Rusted Warfare identity bound to your Arena account.',
  cancelled: 'Binding cancelled. Refresh the lobby list to start again.',
  conflict: 'This Rusted Warfare identity could not be claimed. No connection was retried.',
  expired: 'This binding request expired. Refresh the lobby list to start again.',
  unverified: 'Arena could not verify the binding decision. No connection was retried.',
  'account-unavailable': 'Arena could not verify the account for this binding.',
};

export default function RWBindingConsent() {
  const [prompt, setPrompt] = useState<Prompt>();
  const [notice, setNotice] = useState('');
  const dialog = useRef<HTMLDialogElement>(null);

  useEffect(() => {
    let version = 0;
    const sync = async () => {
      const requested = ++version;
      try {
        const data = await GetRWBindingPrompt() as Prompt | null;
        if (requested === version) {
          if (data) setNotice('');
          setPrompt(data ?? undefined);
        }
      } catch {
        if (requested === version) setPrompt(undefined);
      }
    };
    const offPrompt = EventsOn('rw:binding-changed', sync);
    const offResult = EventsOn('rw:binding-result', (result: string) => setNotice(results[result] ?? ''));
    void sync();
    return () => {
      ++version;
      offPrompt();
      offResult();
    };
  }, []);

  useEffect(() => {
    const element = dialog.current;
    if (prompt && element && !element.open) element.showModal();
    else if (!prompt && element?.open) element.close();
  }, [prompt]);

  const answer = async (confirm: boolean) => {
    if (!prompt) return;
    setPrompt(undefined);
    try {
      await AnswerRWBindingPrompt(prompt.id, confirm);
    } catch {
      setNotice('This binding request is no longer active. Refresh the lobby list to start again.');
    }
  };

  return (
    <>
      {notice && <div className="fixed bottom-5 right-5 z-20 max-w-md">
        <Banner tone="info">{notice} <Button variant="ghost" onClick={() => setNotice('')}>Dismiss</Button></Banner>
      </div>}
      <dialog ref={dialog} aria-labelledby="rw-binding-title" className="m-auto max-w-lg rounded-xl border border-edge bg-panel p-6 text-ink backdrop:bg-black/60"
        onCancel={(event) => { event.preventDefault(); void answer(false); }}>
        {prompt && <div className="space-y-4">
          <h2 id="rw-binding-title" className="text-2xl font-bold">Bind your Rusted Warfare identity?</h2>
          <p>Arena account <strong>#{prompt.account_uid}</strong> will be linked to <strong>{prompt.game_name}</strong> ({prompt.identity_ref}) for the deployment hosting <strong>{prompt.lobby}</strong>.</p>
          <p className="text-sm text-ink-muted">This association persists after logout. It cannot be undone here or used to claim another account’s identity.</p>
          <div className="flex justify-end gap-3">
            <Button variant="outline" autoFocus onClick={() => void answer(false)}>Cancel</Button>
            <Button variant="primary" onClick={() => void answer(true)}>Confirm</Button>
          </div>
        </div>}
      </dialog>
    </>
  );
}
