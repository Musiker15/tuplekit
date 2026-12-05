// SPDX-License-Identifier: AGPL-3.0-only
// Thin wrappers around the browser's WebAuthn JSON helpers.

type Options = { publicKey: Record<string, unknown> };

export function passkeysSupported(): boolean {
  return (
    typeof window.PublicKeyCredential !== "undefined" &&
    typeof PublicKeyCredential.parseCreationOptionsFromJSON === "function"
  );
}

export async function createPasskey(options: Options): Promise<Record<string, unknown>> {
  const publicKey = PublicKeyCredential.parseCreationOptionsFromJSON(
    options.publicKey as unknown as PublicKeyCredentialCreationOptionsJSON,
  );
  const cred = (await navigator.credentials.create({ publicKey })) as PublicKeyCredential | null;
  if (!cred) throw new Error("no credential");
  return cred.toJSON() as unknown as Record<string, unknown>;
}

export async function getPasskey(options: Options): Promise<Record<string, unknown>> {
  const publicKey = PublicKeyCredential.parseRequestOptionsFromJSON(
    options.publicKey as unknown as PublicKeyCredentialRequestOptionsJSON,
  );
  const cred = (await navigator.credentials.get({ publicKey })) as PublicKeyCredential | null;
  if (!cred) throw new Error("no credential");
  return cred.toJSON() as unknown as Record<string, unknown>;
}
