'use strict';

// Strip the single-use code immediately. Only a dashboard fragment may follow it.
async function openRedline() {
  const fragment = location.hash;
  history.replaceState(null, '', '/launch');
  const match = /^#([A-Za-z0-9_-]{43})(\/(?:jobs|runs)\/[^/]+)?$/.exec(fragment);
  if (!match) throw new Error();
  // Serialize first opens in one browser so a second tab sends the
  // session cookie issued to the first, even when both started signed out.
  const redeem = () => fetch('/v1/dashboard/launch/redeem', {
    method: 'POST',
    headers: { 'X-Redline-Launch': match[1] },
    redirect: 'error',
  });
  const response = navigator.locks
    ? await navigator.locks.request('redline-dashboard-launch', redeem)
    : await redeem();
  if (response.status !== 204) throw new Error();
  location.replace(match[2] ? '/#' + match[2] : '/');
}

openRedline().catch(() => {
  document.querySelector('#status').textContent = 'This Redline link expired or could not be opened. Open the result again from your launcher.';
});
