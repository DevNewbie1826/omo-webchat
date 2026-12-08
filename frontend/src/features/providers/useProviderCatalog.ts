import { useCallback, useEffect, useRef, useState } from "react";
import { useT } from "../../i18n";
import { providerErrorMessage } from "./providerErrors";
import {
  disconnectUserProvider,
  listUserProviders,
  saveUserProviderKey,
} from "./providers";
import type { UserProvider } from "./providers";

export interface ProviderCatalogState {
  readonly providers: readonly UserProvider[];
  readonly loading: boolean;
  readonly loadError: boolean;
  readonly actionError: string | null;
  readonly notice: string | null;
  readonly busy: boolean;
  readonly reload: () => Promise<void>;
  readonly saveKey: (provider: string, key: string, region: string) => Promise<boolean>;
  readonly disconnect: (provider: string) => Promise<void>;
}

export function useProviderCatalog(open: boolean): ProviderCatalogState {
  const { t } = useT();
  const [providers, setProviders] = useState<readonly UserProvider[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const loadControllerRef = useRef<AbortController | null>(null);

  const reload = useCallback(async (): Promise<void> => {
    loadControllerRef.current?.abort();
    const controller = new AbortController();
    loadControllerRef.current = controller;
    setLoading(true);
    setLoadError(false);
    try {
      const nextProviders = await listUserProviders(controller.signal);
      if (!controller.signal.aborted) setProviders(nextProviders);
    } catch (error) {
      if (controller.signal.aborted || (error instanceof DOMException && error.name === "AbortError")) return;
      if (error instanceof Error) {
        setLoadError(true);
        return;
      }
      throw error;
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!open) return;
    void reload();
    return () => {
      loadControllerRef.current?.abort();
      loadControllerRef.current = null;
    };
  }, [open, reload]);

  const saveKey = useCallback(async (
    provider: string,
    key: string,
    region: string,
  ): Promise<boolean> => {
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      await saveUserProviderKey(provider, key, region.trim());
      setNotice(t("providers.keySaved"));
      await reload();
      return true;
    } catch (error) {
      if (error instanceof Error) {
        setActionError(providerErrorMessage(error, t));
        return false;
      }
      throw error;
    } finally {
      setBusy(false);
    }
  }, [reload, t]);

  const disconnect = useCallback(async (provider: string): Promise<void> => {
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      await disconnectUserProvider(provider);
      setNotice(t("providers.disconnected"));
      await reload();
    } catch (error) {
      if (error instanceof Error) {
        setActionError(providerErrorMessage(error, t));
        return;
      }
      throw error;
    } finally {
      setBusy(false);
    }
  }, [reload, t]);

  return {
    providers,
    loading,
    loadError,
    actionError,
    notice,
    busy,
    reload,
    saveKey,
    disconnect,
  };
}
