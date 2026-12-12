import { apiJSON } from '#lib/api';

function urlBase64ToUint8Array(base64String: string): Uint8Array {
  const padding = '='.repeat((4 - (base64String.length % 4)) % 4);
  const base64 = (base64String + padding).replace(/-/g, '+').replace(/_/g, '/');
  const raw = atob(base64);
  return Uint8Array.from(raw, (c) => c.charCodeAt(0));
}

export function pushSupported(): boolean {
  return 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;
}

/** Registers the service worker and subscribes this device. Returns a status message. */
export async function subscribeToPush(): Promise<string> {
  if (!pushSupported()) return 'Notifications are not supported in this browser.';
  let publicKey: string;
  try {
    const result = await apiJSON<{ public_key: string }>('/api/v1/push/public-key');
    publicKey = result.public_key;
  } catch {
    return 'Push notifications are not configured on the server.';
  }
  const permission = await Notification.requestPermission();
  if (permission !== 'granted') return 'Notification permission was not granted.';
  const registration = await navigator.serviceWorker.register('/sw.js', { scope: '/' });
  const subscription = await registration.pushManager.subscribe({
    userVisibleOnly: true,
    applicationServerKey: urlBase64ToUint8Array(publicKey) as BufferSource
  });
  const json = subscription.toJSON();
  const keys = (json.keys ?? {}) as { p256dh?: string; auth?: string };
  if (!json.endpoint || !keys.p256dh || !keys.auth) return 'Subscription was incomplete.';
  await apiJSON('/api/v1/push/subscriptions', {
    method: 'POST',
    body: JSON.stringify({ endpoint: json.endpoint, p256dh: keys.p256dh, auth: keys.auth })
  });
  return 'Notifications enabled on this device.';
}
