const STORAGE_KEY = "th-chat-owner-consents";

function consentEntry(userId: string, chatId: string, engineOwner: string): string {
  return JSON.stringify([userId, chatId, engineOwner]);
}

function storedConsents(): Set<string> {
  try {
    const stored = window.localStorage.getItem(STORAGE_KEY);
    return new Set(stored === null ? [] : stored.split("\n"));
  } catch (error) {
    if (error instanceof Error) return new Set();
    throw error;
  }
}

export function hasChatOwnerConsent(userId: string, chatId: string, engineOwner: string): boolean {
  return storedConsents().has(consentEntry(userId, chatId, engineOwner));
}

export function rememberChatOwnerConsent(userId: string, chatId: string, engineOwner: string): void {
  const consents = storedConsents();
  consents.add(consentEntry(userId, chatId, engineOwner));
  try {
    window.localStorage.setItem(STORAGE_KEY, [...consents].join("\n"));
  } catch (error) {
    if (error instanceof Error) return;
    throw error;
  }
}
