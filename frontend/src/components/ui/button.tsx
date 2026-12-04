import { cva, type VariantProps } from 'class-variance-authority'
import type { ComponentProps } from 'react'
import { cn } from '../../lib/utils'

const buttonVariants = cva('inline-flex min-h-10 items-center justify-center gap-2 rounded-lg px-4 py-2 text-sm font-semibold transition-colors', {
  variants: { variant: { default: 'bg-primary text-black hover:bg-emerald-200', outline: 'border border-border hover:bg-white/5' } },
  defaultVariants: { variant: 'default' },
})
export function ButtonLink({className, variant, ...props}: ComponentProps<'a'> & VariantProps<typeof buttonVariants>) {
  return <a className={cn(buttonVariants({variant}), className)} {...props} />
}
