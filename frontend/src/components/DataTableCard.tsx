import type { ReactNode } from 'react';
import Box from '@mui/material/Box';
import Card from '@mui/material/Card';
import LinearProgress from '@mui/material/LinearProgress';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableContainer from '@mui/material/TableContainer';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import Typography from '@mui/material/Typography';
import { getOctopusSurfaces } from '../theme/palette';
import { EmptyState, LoadingSpinner } from './FeedbackAlert';

interface DataTableCardProps {
  loading?: boolean;
  refreshing?: boolean;
  empty: boolean;
  emptyMessage: string;
  subheader?: string;
  footer?: ReactNode;
  embedded?: boolean;
  head: ReactNode;
  children: ReactNode;
}

export function DataTableCard({
  loading = false,
  refreshing = false,
  empty,
  emptyMessage,
  subheader,
  footer,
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
      <Box sx={{ position: 'relative' }}>
        {refreshing && (
          <LinearProgress
            sx={{
              position: 'absolute',
              top: 0,
              left: 0,
              right: 0,
              height: 2,
              zIndex: 2,
              borderRadius: 0,
            }}
          />
        )}
        <TableContainer
          sx={{
            overflowX: 'auto',
            opacity: refreshing ? 0.76 : 1,
            transition: 'opacity 140ms ease',
          }}
        >
          <Table size="small">
            <TableHead>
              <TableRow>{head}</TableRow>
            </TableHead>
            <TableBody>{children}</TableBody>
          </Table>
        </TableContainer>
      </Box>
    );
  };

  const content = (
    <>
      {subheader && (
        <Box
          sx={(theme) => ({
            px: 2,
            py: 1,
            borderBottom: 1,
            borderColor: 'divider',
            bgcolor: getOctopusSurfaces(theme).elevated,
          })}
        >
          <Typography variant="caption" color="text.secondary" display="block">
            {subheader}
          </Typography>
        </Box>
      )}
      {renderBody()}
      {!loading && footer && (
        <Box
          sx={(theme) => ({
            borderTop: 1,
            borderColor: 'divider',
            bgcolor: getOctopusSurfaces(theme).tableHead,
          })}
        >
          {footer}
        </Box>
      )}
    </>
  );

  if (embedded) {
    return content;
  }

  return <Card sx={{ overflow: 'hidden' }}>{content}</Card>;
}
