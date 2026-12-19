"use client"

import * as React from "react"

import { Button, type ButtonProps } from "./button"

export type IconButtonSize = "icon" | "icon-xs" | "icon-sm" | "icon-lg"

export interface IconButtonProps extends Omit<ButtonProps, "size"> {
  /** Accessible name for the icon-only control. */
  label: string
  /** Optional browser tooltip. The accessible name remains `label`. */
  tooltip?: string
  /** Circle diameter, mapped to the Button height tokens. */
  size?: IconButtonSize
  /** Adds an active wash and exposes the toggle state to assistive technology. */
  pressed?: boolean
}

/** Shared circular action for toolbars, headers and compact row actions. */
function IconButton({
  label,
  tooltip,
  size = "icon-sm",
  pressed,
  variant = pressed ? "soft" : "ghost",
  className,
  ...props
}: IconButtonProps): React.JSX.Element {
  return (
    <Button
      {...props}
      variant={variant}
      size={size ?? "icon-sm"}
      aria-label={label}
      aria-pressed={pressed}
      title={tooltip}
      className={className}
    />
  )
}

export { IconButton }
