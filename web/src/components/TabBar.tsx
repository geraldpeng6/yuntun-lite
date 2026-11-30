import type { Route } from "../router";
import { navigate } from "../router";
import { ChatIcon, SettingsIcon, StoreIcon } from "../icons";
import { clsx } from "../clsx";

const TABS = [
  { name: "store", hash: "#/store", label: "Store", Icon: StoreIcon },
  { name: "chat", hash: "#/chat", label: "Chat", Icon: ChatIcon },
  { name: "settings", hash: "#/settings", label: "Settings", Icon: SettingsIcon },
] as const;

export function TabBar({ route }: { route: Route }) {
  return (
    <nav className="tab-bar" aria-label="Main">
      {TABS.map(({ name, hash, label, Icon }) => {
        const active = route.name === name;
        return (
          <a
            key={name}
            className={clsx("tab", active && "on")}
            href={hash}
            aria-current={active ? "page" : undefined}
            onClick={(event) => {
              event.preventDefault();
              navigate(hash);
            }}
          >
            <Icon size={28} animated={active ? "bob" : undefined} />
            <span>{label}</span>
          </a>
        );
      })}
    </nav>
  );
}
