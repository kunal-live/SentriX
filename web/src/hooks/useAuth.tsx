import {
  createContext,
  ReactNode,
  useContext,
  useEffect,
  useState,
} from 'react';
import { Navigate } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';

import {
  apiFetch,
  clearTokens,
  endSession,
  getAccessToken,
  refreshSession,
  startSession,
} from '../lib/api';

export interface AuthUser {
  id: string;
  email: string;
  role: string;
}

interface LoginResponse {
  user: AuthUser;
  access_token: string;
  refresh_token?: string;
  expires_in: number;
}

interface AuthContextValue {
  user: AuthUser | null;
  loading: boolean;
  login: (email: string, password: string, totpCode?: string) => Promise<void>;
  logout: () => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | undefined>(undefined);

export function AuthProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient();
  const [user, setUser] = useState<AuthUser | null>(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let active = true;
    async function loadMe() {
      if (!getAccessToken()) {
        const restored = await refreshSession();
        if (!restored) {
          if (active) setLoading(false);
          return;
        }
      }
      if (!active) return;

      try {
        const me = await apiFetch<AuthUser>('/auth/me');
        if (active) setUser(me);
      } catch {
        if (active) {
          clearTokens();
          setUser(null);
        }
      } finally {
        if (active) setLoading(false);
      }
    }

    loadMe();
    return () => { active = false; };
  }, []);

  async function login(email: string, password: string, totpCode?: string) {
    const response = await startSession<LoginResponse>({
      email,
      password,
      ...(totpCode ? { totp_code: totpCode } : {}),
    });

    queryClient.clear();
    setUser(response.user);
  }

  async function logout() {
    const logout = endSession();
    queryClient.clear();
    setUser(null);
    await logout.catch(() => undefined);
  }

  return (
    <AuthContext.Provider
      value={{
        user,
        loading,
        login,
        logout,
      }}
    >
      {children}
    </AuthContext.Provider>
  );
}

export function useAuth(): AuthContextValue {
  const context = useContext(AuthContext);

  if (!context) {
    throw new Error('useAuth must be used inside AuthProvider');
  }

  return context;
}

export function RequireAuth({ children }: { children: ReactNode }) {
  const { user, loading } = useAuth();

  if (loading) {
    return (
      <div className="h-screen flex items-center justify-center bg-background text-muted">
        Loading SentriX...
      </div>
    );
  }

  if (!user) {
    return <Navigate to="/login" replace />;
  }

  return <>{children}</>;
}
