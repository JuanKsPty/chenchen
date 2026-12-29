/**
 * <LoansCard className? />
 *
 * "Te deben": what the owner lent and has not come back, one row per person, who owes
 * the most first, with the total beside the heading. A row opens that person's
 * movements; from there one opens Categorizar, where the loan is changed or undone.
 * Someone who gave back more than was lent reads "Te devolvió de más". A settled person
 * leaves the card, and with nobody left the card is not there. Not tied to the month on
 * screen: a loan from October is still owed in December.
 */
import { ChevronDownIcon } from 'lucide-react'
import { useId, useState } from 'react'

import type { Entry, Loan } from '@/api/types'
import { Amount, MovementRow, SectionCard } from '@/components/kit'
import { CategorizeSheet } from '@/components/movements/CategorizeSheet'
import { useAccounts, useLoans } from '@/lib/queries'
import { cn } from '@/lib/utils'

export function LoansCard({ className }: { className?: string }) {
  const loans = useLoans()
  const [selected, setSelected] = useState<Entry | null>(null)
  const open = (loans.data?.loans ?? []).filter((loan) => loan.owed.cents !== 0)
  const total = open.reduce((sum, loan) => sum + Math.max(0, loan.owed.cents), 0)

  return (
    <>
      {open.length > 0 && (
        <SectionCard
          title="Te deben"
          layout="list"
          className={className}
          action={<Amount amount={total} className="pr-3 md:pr-4" />}
        >
          <ul className="flex flex-col">
            {open.map((loan) => (
              <LoanItem key={loan.person} loan={loan} onSelect={setSelected} />
            ))}
          </ul>
        </SectionCard>
      )}
      {/* Outside the card: undoing the last loan takes the card away while it closes. */}
      <CategorizeSheet
        entry={selected}
        open={selected !== null}
        onOpenChange={(isOpen) => !isOpen && setSelected(null)}
      />
    </>
  )
}

function LoanItem({ loan, onSelect }: { loan: Loan; onSelect: (entry: Entry) => void }) {
  const [open, setOpen] = useState(false)
  const id = useId()
  const accounts = useAccounts()
  const over = loan.owed.cents < 0

  return (
    <li>
      <button
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen(!open)}
        className="grid min-h-14 w-full cursor-pointer grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-3 rounded-xl px-3 py-2 text-left hover:bg-muted md:px-4"
      >
        <span className="flex min-w-0 flex-col">
          <span className="truncate text-body font-medium">{loan.person}</span>
          {(over || loan.returned.cents > 0) && (
            <span className="text-small font-medium text-muted-foreground">
              {over ? (
                'Te devolvió de más'
              ) : (
                <>
                  Te devolvió <Amount amount={loan.returned} size="inline" /> de{' '}
                  <Amount amount={loan.lent} size="inline" />
                </>
              )}
            </span>
          )}
        </span>
        <Amount amount={Math.abs(loan.owed.cents)} />
        <ChevronDownIcon
          aria-hidden="true"
          className={cn(
            'size-5 text-muted-foreground transition-transform duration-180',
            open && 'rotate-180',
          )}
        />
      </button>
      <ul id={id} hidden={!open}>
        {loan.movements.map((entry) => (
          <li key={entry.id}>
            <MovementRow
              entry={entry}
              account={accounts.data?.accounts.find((a) => a.id === entry.account_id)}
              showDate
              compact
              onSelect={onSelect}
            />
          </li>
        ))}
      </ul>
    </li>
  )
}
