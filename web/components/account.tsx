"use client";

// Accounts are optional and decided at build time. With a Clerk key the app is
// wrapped in Clerk; without one, useAccount() reports "off" and the UI falls
// back to admin tokens. Pages only ever talk to this file, never to Clerk.

import { createContext, useContext, useMemo } from "react";
import { useRouter } from "next/navigation";
import { ClerkProvider, UserButton, useAuth, useClerk } from "@clerk/react";
import { LogIn } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

const publishableKey = process.env.NEXT_PUBLIC_CLERK_PUBLISHABLE_KEY;

type Account = {
  status: "off" | "loading" | "signed-out" | "signed-in";
  userId: string | null;
  /** The session token for API calls, or null when nobody is signed in. */
  getToken: () => Promise<string | null>;
  signIn: () => void;
};

const OFF: Account = {
  status: "off",
  userId: null,
  getToken: async () => null,
  signIn: () => {},
};

const AccountContext = createContext<Account>(OFF);

export const useAccount = () => useContext(AccountContext);

// The app is dark-only, so Clerk's modal borrows the theme's own colors.
const appearance = {
  variables: {
    colorBackground: "var(--card)",
    colorForeground: "var(--foreground)",
    colorMutedForeground: "var(--muted-foreground)",
    colorPrimary: "var(--primary)",
    colorPrimaryForeground: "var(--primary-foreground)",
    colorInput: "var(--input)",
    colorInputForeground: "var(--foreground)",
    colorNeutral: "white",
  },
};

export function AccountProvider({ children }: { children: React.ReactNode }) {
  const router = useRouter();
  if (!publishableKey) return children;
  return (
    <ClerkProvider
      publishableKey={publishableKey}
      appearance={appearance}
      // Without these Clerk reloads the page after sign-in, which would throw
      // away a half-filled form.
      routerPush={(to) => router.push(to)}
      routerReplace={(to) => router.replace(to)}
    >
      <ClerkAccount>{children}</ClerkAccount>
    </ClerkProvider>
  );
}

function ClerkAccount({ children }: { children: React.ReactNode }) {
  const { isLoaded, userId, getToken } = useAuth();
  const clerk = useClerk();
  const account = useMemo<Account>(
    () => ({
      status: !isLoaded ? "loading" : userId ? "signed-in" : "signed-out",
      userId: userId ?? null,
      getToken: async () => (userId ? getToken() : null),
      signIn: () => clerk.openSignIn(),
    }),
    [isLoaded, userId, getToken, clerk]
  );
  return (
    <AccountContext.Provider value={account}>
      {children}
    </AccountContext.Provider>
  );
}

export function AccountButton() {
  const { status, signIn } = useAccount();
  switch (status) {
    case "off":
      return null;
    case "loading":
      return <Skeleton className="size-7 rounded-full" />;
    case "signed-in":
      return <UserButton />;
    case "signed-out":
      return (
        <Button variant="outline" size="sm" onClick={signIn}>
          <LogIn />
          Sign in
        </Button>
      );
  }
}
