import { Link } from 'react-router-dom'
import { EmptyState } from '../components/ui/empty-state'
import { useDocumentTitle } from '../hooks/useDocumentTitle'
import { useT } from '../i18n'

export default function NotFoundPage() {
  const t = useT()
  useDocumentTitle(t('common.notFound.documentTitle'))
  return (
    <div className="page">
      <EmptyState
        as="h1"
        title={t('common.notFound.title')}
        description={t('common.notFound.description')}
        action={
          <Link
            to="/home"
            className="inline-flex min-h-11 items-center rounded-full bg-primary px-5 text-sm font-semibold text-primary-foreground"
          >
            {t('common.notFound.home')}
          </Link>
        }
      />
    </div>
  )
}
