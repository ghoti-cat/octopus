import type { ReactNode } from 'react';
import Box from '@mui/material/Box';
import Card from '@mui/material/Card';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableContainer from '@mui/material/TableContainer';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import Typography from '@mui/material/Typography';
import { EmptyState, LoadingSpinner } from './FeedbackAlert';

interface DataTableCardProps {
  loading?: boolean;
  empty: boolean;
  emptyMessage: string;
  subheader?: string;
  embedded?: boolean;
  head: ReactNode;
  children: ReactNode;
}

export function DataTableCard({
  loading = false,
  empty,
  emptyMessage,
  subheader,
  embedded = false,
  head,
  children,
}: DataTableCardProps) {
  const renderBody = () => {
    if (loading) {
      return <LoadingSpinner />;
    }
    if (empty) {
      return <EmptyState message={emptyMessage} />;
    }
    return (
      <TableContainer sx={{ overflowX: 'auto' }}>
        <Table size="small">
          <TableHead>
            <TableRow>{head}</TableRow>
          </TableHead>
          <TableBody>{children}</TableBody>
        </Table>
      </TableContainer>
    );
  };

  const content = (
    <>
      {subheader && (
        <Box sx={{ px: 2, py: 1.25, borderBottom: 1, borderColor: 'divider' }}>
          <Typography variant="caption" color="text.secondary" display="block">
            {subheader}
          </Typography>
        </Box>
      )}
      {renderBody()}
    </>
  );

  if (embedded) {
    return content;
  }

  return <Card>{content}</Card>;
}
