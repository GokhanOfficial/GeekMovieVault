import { Link } from 'react-router-dom'
import { EmptyState } from '../components/ui/empty-state'
import { useDocumentTitle } from '../hooks/useDocumentTitle'

export default function NotFoundPage() {
  useDocumentTitle('Sayfa bulunamadı')
  return (
    <div className="page">
      <EmptyState
        as="h1"
        title="Bu makara arşivde yok"
        description="Aradığın sayfa taşınmış ya da hiç var olmamış olabilir."
        action={
          <Link
            to="/home"
            className="inline-flex min-h-11 items-center rounded-full bg-primary px-5 text-sm font-semibold text-primary-foreground"
          >
            Anasayfaya dön
          </Link>
        }
      />
    </div>
  )
}
