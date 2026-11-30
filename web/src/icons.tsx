import type { SVGProps } from "react";
import { clsx } from "./clsx";
import { KUBAI_ICONS, type KubaiName } from "./kubai-icons";

type Animated = "spin" | "bob" | "shake" | "send";
type Props = Omit<SVGProps<SVGSVGElement>, "name"> & { size?: number; animated?: Animated };

type KubaiProps = Props & { name: KubaiName };

// Kubai icons carry their own gradients and drop shadow; the margin in the
// viewBox keeps the shadow inside the box at small sizes.
const CENTER = "15.5 12.5";

export function KubaiIcon({ name, size = 22, animated, rotate = 0, className, ...rest }: KubaiProps) {
  const icon = KUBAI_ICONS[name];
  const body = rotate ? `<g transform="rotate(${rotate} ${CENTER})">${icon.body}</g>` : icon.body;
  return (
    <svg
      width={size}
      height={size}
      viewBox={icon.viewBox}
      className={clsx("icon", animated && `anim-${animated}`, className)}
      aria-hidden="true"
      dangerouslySetInnerHTML={{ __html: body }}
      {...rest}
    />
  );
}

export function StoreIcon(props: Props) {
  return <KubaiIcon name="store" {...props} />;
}

export function ChatIcon(props: Props) {
  return <KubaiIcon name="messages" {...props} />;
}

export function SettingsIcon(props: Props) {
  return <KubaiIcon name="settings" {...props} />;
}

export function BackIcon(props: Props) {
  return <KubaiIcon name="chevron-left" {...props} />;
}

export function ReloadIcon({ loading, ...props }: Props & { loading?: boolean }) {
  return <KubaiIcon name="sync" animated={loading ? "spin" : undefined} {...props} />;
}

export function SendIcon(props: Props) {
  return <KubaiIcon name="send" animated="send" {...props} />;
}

export function AttachIcon(props: Props) {
  return <KubaiIcon name="paperclip" {...props} />;
}

export function CopyIcon(props: Props) {
  return <KubaiIcon name="file-text" {...props} />;
}

export function CheckIcon(props: Props) {
  return <KubaiIcon name="circle-check" {...props} />;
}

export function CloseIcon(props: Props) {
  return <KubaiIcon name="circle-x" {...props} />;
}

export function ExternalIcon(props: Props) {
  return <KubaiIcon name="globe" {...props} />;
}

export function PlusIcon(props: Props) {
  return <KubaiIcon name="circle-plus" {...props} />;
}

export function SparkIcon(props: Props) {
  return <KubaiIcon name="bot" animated="bob" {...props} />;
}

export function WrenchIcon(props: Props) {
  return <KubaiIcon name="server" {...props} />;
}

export function ChevronIcon(props: Props) {
  return <KubaiIcon name="chevron-right" rotate={90} {...props} />;
}

export function WarningIcon(props: Props) {
  return <KubaiIcon name="triangle-alert" animated="shake" {...props} />;
}

export function SearchIcon(props: Props) {
  return <KubaiIcon name="search" {...props} />;
}

export function ArrowDownIcon(props: Props) {
  return <KubaiIcon name="chevron-right" rotate={90} {...props} />;
}

export function StopIcon(props: Props) {
  return <KubaiIcon name="circle-x" {...props} />;
}

export function LockIcon(props: Props) {
  return <KubaiIcon name="lock" {...props} />;
}

export function GridIcon(props: Props) {
  return <KubaiIcon name="grid" {...props} />;
}

export const AppIcon = GridIcon;
