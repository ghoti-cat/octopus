import type { ReactNode } from 'react';
import Box from '@mui/material/Box';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import CardHeader from '@mui/material/CardHeader';
import Stack from '@mui/material/Stack';
import { MONO_FONT_FAMILY, getOctopusSurfaces } from '../theme/palette';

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
        <Box
          component="span"
          sx={(theme) => ({
            display: 'inline-flex',
            alignItems: 'center',
            justifyContent: 'center',
            minWidth: 22,
            height: 20,
            px: 0.75,
            borderRadius: '5px',
            border: '1px solid',
            borderColor: getOctopusSurfaces(theme).borderStrong,
            bgcolor: getOctopusSurfaces(theme).recessed,
            color: 'text.secondary',
            fontFamily: MONO_FONT_FAMILY,
            fontVariantNumeric: 'tabular-nums',
            fontSize: '0.72rem',
            fontWeight: 600,
          })}
        >
          {count}
        </Box>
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
          pb: 1.25,
          borderBottom: 1,
          borderColor: 'divider',
          flexWrap: 'wrap',
          rowGap: 1,
          columnGap: 1.5,
          '& .MuiCardHeader-content': {
            minWidth: 0,
          },
          '& .MuiCardHeader-action': {
            m: 0,
            alignSelf: 'center',
            flexShrink: 0,
          },
        }}
      />
      <CardContent sx={{ pt: 2 }}>{children}</CardContent>
    </Card>
  );
}
