import type { ReactNode } from 'react';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import CardHeader from '@mui/material/CardHeader';
import Chip from '@mui/material/Chip';
import Stack from '@mui/material/Stack';

interface SectionCardProps {
  title: ReactNode;
  count?: number;
  action?: ReactNode;
  children: ReactNode;
}

export function SectionCard({ title, count, action, children }: SectionCardProps) {
  const headerTitle =
    count !== undefined ? (
      <Stack direction="row" spacing={1} alignItems="center">
        <span>{title}</span>
        <Chip size="small" variant="outlined" label={count} />
      </Stack>
    ) : (
      title
    );

  return (
    <Card>
      <CardHeader
        title={headerTitle}
        action={action}
        slotProps={{ title: { variant: 'subtitle1' } }}
        sx={{
          pb: 0,
          '& .MuiCardHeader-action': {
            m: 0,
            alignSelf: 'center',
          },
        }}
      />
      <CardContent sx={{ pt: 1.5 }}>{children}</CardContent>
    </Card>
  );
}
