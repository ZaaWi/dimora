import { useState } from 'react';
import { request } from '../api';
import { View, useApp, errorMessage } from '../ui';

export default function Account({ name, refresh }: { name: string; refresh: () => void }) {
  const app = useApp();
  const [display, setDisplay] = useState(name);
  const [current, setCurrent] = useState('');
  const [next, setNext] = useState('');
  const [confirm, setConfirm] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function save(password: boolean) {
    if (password && next !== confirm) {
      setError('The new passwords do not match.');
      return;
    }
    setBusy(true);
    setError('');
    try {
      if (password) {
        await request('POST', '/api/v1/auth/password', 'personal', {
          current_password: current,
          new_password: next,
        });
        setNext('');
        setCurrent('');
        setConfirm('');
        app.toast('Password changed. Other sessions signed out.');
      } else {
        await request('PATCH', '/api/v1/auth/profile', 'personal', { display_name: display.trim() });
        setDisplay(display.trim());
        refresh();
        app.toast('Profile saved');
      }
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <View>
      <div className="page-head">
        <h1>My account</h1>
        <span className="muted">@{app.username}</span>
      </div>
      {error && (
        <p className="error-box" role="alert">
          {error}
        </p>
      )}
      <div className="cards">
        <form
          className="card"
          onSubmit={(e) => {
            e.preventDefault();
            void save(false);
          }}
        >
          <h2>Profile</h2>
          <div className="field">
            <label htmlFor="display">Display name</label>
            <input
              className="input"
              id="display"
              maxLength={80}
              value={display}
              onChange={(e) => setDisplay(e.target.value)}
            />
          </div>
          <button className="btn primary" disabled={busy || display === name}>
            Save profile
          </button>
        </form>
        <form
          className="card"
          onSubmit={(e) => {
            e.preventDefault();
            void save(true);
          }}
        >
          <h2>Change password</h2>
          <p className="small muted">
            Use 12–72 bytes. Changing your password signs you out on other devices.
          </p>
          {['Current password', 'New password', 'Confirm new password'].map((label, i) => (
            <div key={label} className="field">
              <label htmlFor={'pw' + i}>{label}</label>
              <input
                id={'pw' + i}
                className="input"
                required
                type="password"
                autoComplete={i ? 'new-password' : 'current-password'}
                value={[current, next, confirm][i]}
                onChange={(e) => [setCurrent, setNext, setConfirm][i](e.target.value)}
              />
            </div>
          ))}
          <button disabled={busy} className="btn primary">
            Change password
          </button>
        </form>
      </div>
    </View>
  );
}
