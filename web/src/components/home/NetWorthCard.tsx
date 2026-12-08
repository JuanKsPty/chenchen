/**
 * <NetWorthCard accounts? netWorth? className? />
 *
 *   accounts  the account list (useAccounts().data?.accounts), for the breakdown
 *   netWorth  the API's net worth (useAccounts().data?.net_worth), for the total
 *
 * The app's one solid veranera block (spec card/surface). Tienes in display, then
 * Debes · Inversiones · Patrimonio total in three columns. The figures are the three
 * account groups' totals (lib/account groupAccounts), so they read like Cuentas: Tienes
 * is the bank accounts, Inversiones is a broker's cash plus its positions. Patrimonio
 * total is the API's total, Tienes − Debes + Inversiones. A card someone else pays is in
 * none of them: it is in its own group, Tarjetas de otros, which has no total, so Debes
 * is only what the owner owes.
 *
 * Between the figure and the breakdown, how the net worth moved month by month
 * (NetWorthTrend), once there are two months to compare.
 *
 * The amounts start hidden ("$••••") every time the page loads, so the card can be on
 * screen in front of someone. The eye button at the top right shows them until the next
 * load, or hides them again; the chart's line still shows its shape while they are
 * hidden.
 *
 * Without data yet it keeps its shape with placeholders. From lg it is at least
 * 280px tall, the figure on top and the breakdown at the bottom.
 */
import { useId, useMemo, useState } from 'react'
import { EyeIcon, EyeOffIcon } from 'lucide-react'

import type { Account, Amount as AmountValue, NetWorth } from '@/api/types'
import { Amount } from '@/components/kit'
import { NetWorthTrend } from '@/components/home/NetWorthTrend'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { amountOf, groupAccounts } from '@/lib/account'
import { cn } from '@/lib/utils'

export function NetWorthCard({
  accounts,
  netWorth,
  className,
}: {
  accounts?: Account[]
  netWorth?: NetWorth
  className?: string
}) {
  const headingId = useId()
  const [hidden, setHidden] = useState(true)

  const totals = useMemo(() => {
    if (!accounts) return null
    const byGroup = new Map(
      groupAccounts(accounts).map((group) => [group.key, group.total]),
    )
    const zero = amountOf(0)
    return {
      has: byGroup.get('cuentas') ?? zero,
      owes: byGroup.get('tarjetas') ?? zero,
      invested: byGroup.get('inversiones') ?? zero,
    }
  }, [accounts])

  const breakdown =
    totals && netWorth
      ? ([
          { label: 'Debes', amount: totals.owes },
          { label: 'Inversiones', amount: totals.invested },
          { label: 'Patrimonio total', amount: netWorth.total },
        ] satisfies { label: string; amount: AmountValue }[])
      : null

  return (
    <section
      aria-labelledby={headingId}
      aria-busy={!netWorth || undefined}
      className={cn(
        'flex min-w-0 flex-col justify-between gap-4 rounded-2xl bg-primary p-4 text-primary-foreground md:p-6 lg:min-h-70 lg:gap-8',
        className,
      )}
    >
      <div className="flex items-start justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1 lg:gap-2">
          <h2 id={headingId} className="text-body font-semibold">
            Tienes
          </h2>
          {totals ? (
            <p>
              <Amount amount={totals.has} size="display" hidden={hidden} />
            </p>
          ) : (
            <Placeholder className="h-13 w-56" />
          )}
        </div>
        <Button
          variant="ghost"
          size="icon"
          aria-pressed={!hidden}
          aria-label={hidden ? 'Mostrar montos' : 'Ocultar montos'}
          onClick={() => setHidden((h) => !h)}
          className="-mt-2 -mr-2 shrink-0 text-primary-foreground hover:bg-primary-foreground/15 focus-visible:ring-primary-foreground/60"
        >
          {hidden ? <EyeOffIcon aria-hidden="true" /> : <EyeIcon aria-hidden="true" />}
        </Button>
      </div>

      {netWorth && <NetWorthTrend hidden={hidden} />}

      {/* Three equal columns. Each is at least as wide as its amount, so a figure
          wider than a third (a 320px phone, a seven-figure balance) sends
          Patrimonio total to its own line instead of running into its neighbour or
          past the card's edge. The 1px keeps rounding from wrapping a row that fits.
          The amounts sit at the bottom, so a label that wraps ("Patrimonio total" on
          a phone) does not push its figure below the others. */}
      <dl className="flex flex-wrap gap-4 lg:gap-6">
        {(breakdown ?? PLACEHOLDER_LABELS.map((label) => ({ label, amount: null }))).map(
          ({ label, amount }) => (
            <div
              key={label}
              className="flex grow basis-[calc((100%-2rem)/3-1px)] flex-col lg:basis-[calc((100%-3rem)/3-1px)]"
            >
              <dt className="text-small font-medium">{label}</dt>
              <dd className="mt-auto">
                {amount ? (
                  <Amount amount={amount} hidden={hidden} />
                ) : (
                  <Placeholder className="my-1 h-4 w-20" />
                )}
              </dd>
            </div>
          ),
        )}
      </dl>
    </section>
  )
}

const PLACEHOLDER_LABELS = ['Debes', 'Inversiones', 'Patrimonio total'] as const

/** A skeleton that reads on the veranera ground: white at low strength. */
function Placeholder({ className }: { className?: string }) {
  return (
    <Skeleton aria-hidden="true" className={cn('bg-primary-foreground/20', className)} />
  )
}
